package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func (s *Store) migratePersonalVaultReminders() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS personal_vault_reminders (
 item TEXT PRIMARY KEY, stage INTEGER NOT NULL, notification INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS personal_vault_reminder_removed AFTER DELETE ON secrets
WHEN OLD.kind='desk-private' BEGIN
 UPDATE notifications SET state='replaced', updated=strftime('%Y-%m-%dT%H:%M:%SZ','now')
  WHERE state='open' AND id=(SELECT notification FROM personal_vault_reminders WHERE item=OLD.name);
 DELETE FROM personal_vault_reminders WHERE item=OLD.name;
END;`)
	return err
}

type scheduledVaultReplacement struct {
	id, ciphertext string
	stage          int
}

// QueuePersonalVaultReminders transactionally records each reached stage and
// queues neutral notifications. A missed advance notice is only sent until
// the date of replacement, at which point the due notice supersedes it.
func (s *Store) QueuePersonalVaultReminders(now time.Time) ([]*Notification, error) {
	if s.box == nil || s.SecretProblem() != "" {
		return nil, nil
	}
	pending, err := s.scheduledVaultReplacements(now)
	if err != nil {
		return nil, err
	}
	var queued []*Notification
	for _, item := range pending {
		n, err := s.queuePersonalVaultReminder(item, now)
		if err != nil {
			return queued, err
		}
		if n != nil {
			queued = append(queued, n)
		}
	}
	return queued, nil
}

func (s *Store) scheduledVaultReplacements(now time.Time) ([]scheduledVaultReplacement, error) {
	rows, err := s.db.Query(`SELECT v.name, v.value, coalesce(r.stage, 0) FROM secrets v
	 LEFT JOIN personal_vault_reminders r ON r.item=v.name
	 WHERE v.kind=? AND coalesce(r.stage, 0)<2 ORDER BY v.name`, personalKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	today := now.Format(time.DateOnly)
	withinWeek := now.AddDate(0, 0, 7).Format(time.DateOnly)
	var pending []scheduledVaultReplacement
	for rows.Next() {
		var item scheduledVaultReplacement
		var priorStage int
		if err := rows.Scan(&item.id, &item.ciphertext, &priorStage); err != nil {
			return nil, err
		}
		var meta struct{ ID, ReplaceBy string }
		if !secret.Encrypted(item.ciphertext) || json.Unmarshal([]byte(s.open(item.ciphertext)), &meta) != nil || meta.ID != item.id {
			return nil, fmt.Errorf("не удалось открыть хранилище")
		}
		if meta.ReplaceBy == "" || meta.ReplaceBy > withinWeek {
			continue
		}
		item.stage = 1
		if meta.ReplaceBy <= today {
			item.stage = 2
		}
		if item.stage > priorStage {
			pending = append(pending, item)
		}
	}
	return pending, rows.Err()
}

func (s *Store) queuePersonalVaultReminder(item scheduledVaultReplacement, now time.Time) (*Notification, error) {
	var queued *Notification
	err := s.workTx(func(tx *sql.Tx) error {
		// The ciphertext check rejects a schedule changed after the scan.
		result, err := tx.Exec(`INSERT INTO personal_vault_reminders(item,stage)
		 SELECT name,? FROM secrets WHERE name=? AND kind=? AND value=?
		 ON CONFLICT(item) DO UPDATE SET stage=excluded.stage WHERE stage<excluded.stage`,
			item.stage, item.id, personalKind, item.ciphertext)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		stamp := now.Format(time.RFC3339)
		if err := closePersonalVaultReminder(tx, item.id, stamp); err != nil {
			return err
		}
		n := &Notification{Source: "core", Title: "Замена записи хранилища", Level: "warn",
			Summary: "До срока замены осталось не больше недели. Проверьте личное хранилище.",
			State:   NotifyOpen, Created: stamp, Updated: stamp, Delivered: "{}"}
		if item.stage == 2 {
			n.Level = "alert"
			n.Summary = "Наступил срок замены. Проверьте личное хранилище."
		}
		n.Kind = NotifyKindOf(n)
		result, err = tx.Exec(`INSERT INTO notifications(source,title,level,summary,state,created,updated,kind,key)
		 VALUES(?,?,?,?,?,?,?,?,'')`, n.Source, n.Title, n.Level, n.Summary, n.State, n.Created, n.Updated, n.Kind)
		if err != nil {
			return err
		}
		n.ID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE personal_vault_reminders SET notification=? WHERE item=?", n.ID, item.id); err != nil {
			return err
		}
		queued = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	if queued != nil {
		s.touch(ScreenNotifications)
	}
	return queued, nil
}

func closePersonalVaultReminder(tx *sql.Tx, id, stamp string) error {
	_, err := tx.Exec(`UPDATE notifications SET state=?, updated=? WHERE state='open'
	 AND id=(SELECT notification FROM personal_vault_reminders WHERE item=?)`, NotifyReplaced, stamp, id)
	return err
}
