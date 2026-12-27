package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Запись и квитанция попадают в одну транзакцию. Повтор после обрыва
// не открывает ещё одну сессию, даже если исходная уже закрыта.
func (s *Store) ApplyDevelopmentNote(event, digest string, expires int64, consumer int64, label, text string, keep int) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now()
	if expires <= now.Unix() {
		return 0, errors.New("истёк срок события")
	}
	if _, err = tx.Exec("DELETE FROM development_receipts WHERE expires <= ?", now.Unix()); err != nil {
		return 0, err
	}
	res, err := tx.Exec("INSERT INTO development_receipts(event,digest,expires) VALUES(?,?,?) ON CONFLICT(event) DO NOTHING", event, digest, expires)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n == 0 {
		var previous string
		if err = tx.QueryRow("SELECT digest FROM development_receipts WHERE event=?", event).Scan(&previous); err != nil {
			return 0, err
		}
		if previous != digest {
			return 0, errors.New("событие изменилось при повторе")
		}
		return 0, nil
	}
	if text == "" {
		return 0, tx.Commit()
	}
	stamp := now.Format(time.RFC3339)
	_, err = tx.Exec(`INSERT INTO memory_sessions(consumer_id,agent,model,started)
 SELECT ?,?,'',? WHERE NOT EXISTS (SELECT 1 FROM memory_sessions WHERE consumer_id=? AND ended='')`, consumer, label, stamp, consumer)
	if err != nil {
		return 0, err
	}
	var id int64
	var summary string
	err = tx.QueryRow("SELECT id,summary FROM memory_sessions WHERE consumer_id=? AND ended='' ORDER BY id DESC LIMIT 1", consumer).Scan(&id, &summary)
	if err != nil {
		return 0, err
	}
	runes := []rune(strings.TrimSpace(summary + "\n" + text))
	if len(runes) > keep {
		runes = runes[len(runes)-keep:]
	}
	if _, err = tx.Exec("UPDATE memory_sessions SET summary=?,updated=? WHERE id=?", string(runes), stamp, id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

type DevelopmentRule struct {
	Fingerprint string `json:"fingerprint"`
	Agent       string `json:"agent"`
	Client      string `json:"client"`
	Path        string `json:"path"`
	Peer        string `json:"peer"`
	Process     bool   `json:"process"`
	Import      bool   `json:"import"`
	Export      bool   `json:"export"`
}

func (r DevelopmentRule) ID() string {
	raw, _ := json.Marshal(r)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s *Store) DevelopmentRules() ([]DevelopmentRule, error) {
	rows, err := s.db.Query("SELECT agent,client,path,peer,fingerprint,can_process,can_import,can_export FROM development_rules ORDER BY agent,path,client,peer")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []DevelopmentRule
	for rows.Next() {
		var r DevelopmentRule
		if err = rows.Scan(&r.Agent, &r.Client, &r.Path, &r.Peer, &r.Fingerprint, &r.Process, &r.Import, &r.Export); err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, rows.Err()
}
func (s *Store) AddDevelopmentRule(r DevelopmentRule) error {
	res, err := s.db.Exec("INSERT INTO development_rules(id,agent,client,path,peer,fingerprint,can_process,can_import,can_export) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING", r.ID(), r.Agent, r.Client, r.Path, r.Peer, r.Fingerprint, r.Process, r.Import, r.Export)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("сначала отзовите прежнее разрешение этой пары")
	}
	return nil
}
func (s *Store) DeleteDevelopmentRule(id string) error {
	res, err := s.db.Exec("DELETE FROM development_rules WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("правило уже изменилось")
	}
	return nil
}
