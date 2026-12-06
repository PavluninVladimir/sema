package store

import (
	"database/sql"
	"fmt"
	"time"
)

// ApplyProviderRemoval сохраняет изменение подключения и удаляет его ключи
// вместе. Before берётся из настроек, по которым движок построил изменения.
func (s *Store) ApplyProviderRemoval(changes []SettingChange, priceNoticeKey string, secrets ...string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, change := range changes {
		var before string
		err := tx.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key = ?), '')`, change.Key).Scan(&before)
		if err != nil {
			return err
		}
		if before != change.Before {
			return fmt.Errorf("настройки моделей изменились, откройте провайдера и повторите удаление")
		}
		if before == change.After {
			continue
		}
		if err := writeSetting(tx, change.Key, change.After); err != nil {
			return err
		}
	}
	for _, name := range secrets {
		if _, err := tx.Exec(`DELETE FROM secrets WHERE name = ?`, name); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM secret_log WHERE name = ?`, name); err != nil {
			return err
		}
	}
	var closed sql.Result
	if priceNoticeKey != "" {
		now := time.Now().Format(time.RFC3339)
		closed, err = tx.Exec(closeNotificationSQL, NotifyDone, "провайдер отключён", now, now, priceNoticeKey)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, change := range changes {
		if change.Before != change.After {
			s.bumpSetting(change.Key)
			s.logSettingChange(change)
		}
	}
	if closed != nil {
		if n, _ := closed.RowsAffected(); n > 0 {
			s.touch(ScreenNotifications)
		}
	}
	return nil
}
