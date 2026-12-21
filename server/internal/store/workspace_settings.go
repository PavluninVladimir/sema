package store

import (
	"database/sql"
	"errors"

	"strings"
)

var (
	ErrSettingsFormat = errors.New("проверьте версию формы, область и значения полей")
	ErrSettingsStale  = errors.New("настройки изменились. Сверьте значения и повторите сохранение")
)

func migrateWorkspaceSettings(tx *sql.Tx) error {
	_, err := tx.Exec(`
 CREATE TABLE IF NOT EXISTS workspace_setting_versions(key TEXT PRIMARY KEY,revision INTEGER NOT NULL DEFAULT 0);
 CREATE TRIGGER IF NOT EXISTS workspace_setting_added AFTER INSERT ON settings
 BEGIN UPDATE workspace_setting_versions SET revision=revision+1 WHERE key=NEW.key; END;
 CREATE TRIGGER IF NOT EXISTS workspace_setting_changed AFTER UPDATE OF value ON settings WHEN NEW.value IS NOT OLD.value
 BEGIN UPDATE workspace_setting_versions SET revision=revision+1 WHERE key=NEW.key; END;
 CREATE TRIGGER IF NOT EXISTS workspace_setting_reset AFTER DELETE ON settings
 BEGIN UPDATE workspace_setting_versions SET revision=revision+1 WHERE key=OLD.key; END;`)
	if err != nil {
		return err
	}
	defs := SettingDefs()
	if len(defs) == 0 {
		return nil
	}
	keys := make([]any, len(defs))
	for i, d := range defs {
		keys[i] = d.Key
	}
	_, err = tx.Exec("INSERT OR IGNORE INTO workspace_setting_versions(key) VALUES (?)"+strings.Repeat(",(?)", len(keys)-1), keys...)
	return err
}

type settingState struct {
	raw sql.NullString
	rev int64
}

func currentSetting(tx interface{ QueryRow(string, ...any) *sql.Row }, key string) (settingState, error) {
	var state settingState
	err := tx.QueryRow(`SELECT v.revision,s.value FROM workspace_setting_versions v LEFT JOIN settings s ON s.key=v.key WHERE v.key=?`, key).Scan(&state.rev, &state.raw)
	return state, err
}

func (s *Store) commitSettingChanges(tx *sql.Tx, changes []SettingChange) error {
	var err error
	for _, change := range changes {
		if change.Removed {
			err = deleteSettingRow(tx, change.Key)
		} else {
			err = writeSetting(tx, change.Key, change.After)
		}
		if err != nil {
			return err
		}
		if err = s.logSettingChange(change, tx); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, change := range changes {
		s.bumpSetting(change.Key)
	}
	return nil
}

func (s *Store) migrateDeskSettingVersions() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = migrateWorkspaceSettings(tx); err != nil {
		return err
	}
	return tx.Commit()
}
