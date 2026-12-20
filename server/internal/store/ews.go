package store

// Номера писем ящиков Exchange. У EWS нет номеров IMAP: письмо — это
// ItemId, и он меняется при переносе. Переходник (mail/ews) раздаёт
// номера сам и хранит их здесь, иначе каждый сеанс нумеровал бы заново,
// а курсоры папок «на месте» и дозагрузка указывали бы не туда.
// Папка — по FolderId: переименование номеров не меняет.

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const ewsSchema = `
CREATE TABLE IF NOT EXISTS ews_folders (
	account TEXT NOT NULL,
	folder TEXT NOT NULL,
	validity INTEGER NOT NULL,
	next_uid INTEGER NOT NULL,
	sync_state TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, folder)
);
CREATE TABLE IF NOT EXISTS ews_items (
	account TEXT NOT NULL,
	folder TEXT NOT NULL,
	item TEXT NOT NULL,
	uid INTEGER NOT NULL,
	kind TEXT NOT NULL DEFAULT '',
	received TEXT NOT NULL DEFAULT '',
	seen INTEGER NOT NULL DEFAULT 0,
	flagged INTEGER NOT NULL DEFAULT 0,
	draft INTEGER NOT NULL DEFAULT 0,
	message_id TEXT NOT NULL DEFAULT '',
	size INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (account, folder, item)
);
`

// EWSFolder — номерное хозяйство папки Exchange.
type EWSFolder struct {
	Validity uint32
	Next     uint32
	Sync     string
}

// EWSItem — письмо папки Exchange без тела.
type EWSItem struct {
	ID        string
	Kind      string
	UID       uint32
	Received  time.Time
	Seen      bool
	Flagged   bool
	Draft     bool
	MessageID string
	Size      int64
}

func (s *Store) migrateEWS() error {
	_, err := s.db.Exec(ewsSchema)
	return err
}

// EWSFolderLoad — состояние папки и её письма (пустое состояние — папку
// ещё не видели).
func (s *Store) EWSFolderLoad(account, folder string) (EWSFolder, []EWSItem, error) {
	var st EWSFolder
	err := s.db.QueryRow(`SELECT validity, next_uid, sync_state FROM ews_folders WHERE account = ? AND folder = ?`,
		account, folder).Scan(&st.Validity, &st.Next, &st.Sync)
	if err == sql.ErrNoRows {
		return EWSFolder{}, nil, nil
	}
	if err != nil {
		return st, nil, err
	}
	rows, err := s.db.Query(`SELECT item, uid, kind, received, seen, flagged, draft, message_id, size
		FROM ews_items WHERE account = ? AND folder = ?`, account, folder)
	if err != nil {
		return st, nil, err
	}
	defer rows.Close()
	var out []EWSItem
	for rows.Next() {
		var it EWSItem
		var received string
		if err := rows.Scan(&it.ID, &it.UID, &it.Kind, &received, &it.Seen, &it.Flagged, &it.Draft, &it.MessageID, &it.Size); err != nil {
			return st, nil, err
		}
		it.Received, _ = time.Parse(time.RFC3339, received)
		out = append(out, it)
	}
	return st, out, rows.Err()
}

// EWSFolderSave записывает состояние папки, новые и изменённые письма и
// убирает ушедшие — одной транзакцией.
func (s *Store) EWSFolderSave(account, folder string, st EWSFolder, upsert []EWSItem, drop []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO ews_folders (account, folder, validity, next_uid, sync_state) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (account, folder) DO UPDATE SET validity = excluded.validity, next_uid = excluded.next_uid,
		sync_state = excluded.sync_state`, account, folder, st.Validity, st.Next, st.Sync); err != nil {
		return err
	}
	if err := ewsWriteItems(tx, account, folder, upsert, true); err != nil {
		return err
	}
	if err := ewsDrop(tx, account, folder, drop); err != nil {
		return err
	}
	return tx.Commit()
}

// EWSItemsUpdate правит флаги известных писем и убирает ушедшие; письмо,
// которого в папке уже нет, не появляется снова.
func (s *Store) EWSItemsUpdate(account, folder string, update []EWSItem, drop []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ewsWriteItems(tx, account, folder, update, false); err != nil {
		return err
	}
	if err := ewsDrop(tx, account, folder, drop); err != nil {
		return err
	}
	return tx.Commit()
}

// EWSFolderReset забывает папку: номера начнутся заново с новым поколением.
func (s *Store) EWSFolderReset(account, folder string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM ews_items WHERE account = ? AND folder = ?`, account, folder); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ews_folders WHERE account = ? AND folder = ?`, account, folder); err != nil {
		return err
	}
	return tx.Commit()
}

// EWSForget забывает все номера ящика: ящик отключили или сменили сервер.
func (s *Store) EWSForget(account string) error {
	if _, err := s.db.Exec(`DELETE FROM ews_items WHERE account = ?`, account); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ews_folders WHERE account = ?`, account)
	return err
}

func ewsWriteItems(tx *sql.Tx, account, folder string, items []EWSItem, insert bool) error {
	if len(items) == 0 {
		return nil
	}
	q := `UPDATE ews_items SET kind = ?, received = ?, seen = ?, flagged = ?, draft = ?, message_id = ?, size = ?
		WHERE account = ? AND folder = ? AND item = ?`
	if insert {
		q = `INSERT INTO ews_items (uid, kind, received, seen, flagged, draft, message_id, size, account, folder, item)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (account, folder, item) DO UPDATE SET uid = excluded.uid, kind = excluded.kind,
			received = excluded.received, seen = excluded.seen, flagged = excluded.flagged, draft = excluded.draft,
			message_id = excluded.message_id, size = excluded.size`
	}
	stmt, err := tx.Prepare(q)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		args := []any{it.Kind, ewsTime(it.Received), it.Seen, it.Flagged, it.Draft, it.MessageID, it.Size, account, folder, it.ID}
		if insert {
			args = append([]any{it.UID}, args...)
		}
		if _, err := stmt.Exec(args...); err != nil {
			return fmt.Errorf("ews_items: %w", err)
		}
	}
	return nil
}

func ewsDrop(tx *sql.Tx, account, folder string, ids []string) error {
	for len(ids) > 0 {
		n := min(len(ids), 400)
		part := ids[:n]
		ids = ids[n:]
		args := []any{account, folder}
		for _, id := range part {
			args = append(args, id)
		}
		q := `DELETE FROM ews_items WHERE account = ? AND folder = ? AND item IN (?` + strings.Repeat(",?", len(part)-1) + `)`
		if _, err := tx.Exec(q, args...); err != nil {
			return err
		}
	}
	return nil
}

func ewsTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
