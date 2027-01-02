package store

import (
	"fmt"
	"strings"
	"time"
)

// CommitModelSettings checks the settings used to build the import and applies
// them together. Provider keys are only ever inserted under vacant names.
func (s *Store) CommitModelSettings(changes []SettingChange, keys map[string]string, vacantKeys []string) error {
	return s.commitModelSettings(changes, keys, vacantKeys, nil, "")
}

func (s *Store) CommitModelSettingsForFullProfile(changes []SettingChange, keys map[string]string, vacantKeys []string, peer, binding, group string) error {
	if s.IsSourceDesk() || peer == "" || binding == "" || group == "" {
		return ErrFederation
	}
	return s.commitModelSettings(changes, keys, vacantKeys, &profileCopyOwner{peer, binding}, group)
}

func (s *Store) commitModelSettings(changes []SettingChange, keys map[string]string, vacantKeys []string, owner *profileCopyOwner, group string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if owner != nil {
		if err := prepareProfileOwnership(tx); err != nil {
			return err
		}
		// Прежний импорт объединяет списки моделей и провайдеров, поэтому
		// автоматически стирать изменения этих списков опасно.
		if err := markProfileOwnership(tx, *owner, group, true, ""); err != nil {
			return err
		}
	}
	for _, name := range vacantKeys {
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM secrets WHERE name = ?)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("ключ провайдера изменился во время переноса")
		}
	}

	var updates []SettingChange
	for _, change := range changes {
		var before string
		if err := tx.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key = ?), '')`, change.Key).Scan(&before); err != nil {
			return err
		}
		if before != change.Before {
			return fmt.Errorf("настройки моделей изменились во время переноса")
		}
		if before != change.After {
			updates = append(updates, change)
		}
	}

	for name, value := range keys {
		if s.box == nil || !strings.HasPrefix(name, "model:") {
			return fmt.Errorf("нет безопасного хранилища для ключей моделей")
		}
		sealed, err := s.box.Seal(value)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
INSERT INTO secrets (name, kind, value, public, note, created, created_by)
VALUES (?, ?, ?, '', 'перенос ключа провайдера моделей', ?, ?)
ON CONFLICT(name) DO NOTHING`, name, SecretToken, sealed, time.Now().Format(time.RFC3339), SecretByHuman); err != nil {
			return err
		}
	}
	return s.commitSettingChanges(tx, updates, nil)
}

// SealModelTransferKey never returns the plaintext when encryption fails.
func (s *Store) SealModelTransferKey(value string) (string, error) {
	if s.box == nil {
		return "", fmt.Errorf("нет безопасного хранилища для ключей моделей")
	}
	return s.box.Seal(value)
}

// SecretExists includes records that cannot be opened or read by the caller.
func (s *Store) SecretExists(name string) bool {
	_, ok := s.rawSecret(name)
	return ok
}
