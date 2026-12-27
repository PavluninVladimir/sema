package store

import (
	"database/sql"
	"strconv"
)

// SettingNumber описывает показанное значение и версию одного и того же
// снимка. Текст, секреты и параметры с особыми последствиями сюда не входят.
type SettingNumber struct {
	Key, Value string
	Revision   int64
}

func numberField(key string) (SettingDef, bool) {
	d, ok := LookupSetting(key)
	return d, ok && !d.Careful && !nameSmellsSecret(key) && (d.Kind == SettingCount || d.Kind == SettingPositive)
}

func (s *Store) ReadSettingNumber(key string) (SettingNumber, error) {
	d, ok := numberField(key)
	if !ok {
		return SettingNumber{}, ErrSettingsFormat
	}
	state, err := currentSetting(s.db, key)
	if err != nil {
		return SettingNumber{}, err
	}
	return SettingNumber{key, strconv.Itoa(d.readNumber(state.raw.String)), state.rev}, nil
}

// SaveSettingNumbers обслуживает проверенные параметры штатной команды
// интерфейса. Права и перечень ключей остаются у исходного обработчика.
// Путь рабочего пространства отдельно проверяет членство и ограничения.
func (s *Store) SaveSettingNumbers(edits []SettingNumber) ([]SettingNumber, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockSettingVersions(tx); err != nil {
		return nil, err
	}
	var changes []SettingChange
	var stale []SettingNumber
	seen := map[string]bool{}
	for _, v := range edits {
		d, ok := numberField(v.Key)
		if !ok || v.Revision < 0 || seen[v.Key] {
			return nil, ErrSettingsFormat
		}
		seen[v.Key] = true
		value, err := d.Check(v.Value)
		if err != nil {
			return nil, ErrSettingsFormat
		}
		state, err := currentSetting(tx, v.Key)
		if err != nil {
			return nil, err
		}
		if state.rev != v.Revision {
			stale = append(stale, SettingNumber{v.Key, strconv.Itoa(d.readNumber(state.raw.String)), state.rev})
			continue
		}
		if !state.raw.Valid || state.raw.String != value {
			changes = append(changes, SettingChange{Key: v.Key, Before: state.raw.String, After: value})
		}
	}
	if len(stale) > 0 {
		return stale, ErrSettingsStale
	}
	return nil, s.commitSettingChanges(tx, changes, nil)
}

func lockSettingVersions(tx *sql.Tx) error {
	// Занять запись до сверки версий, в том числе при записи из старого клиента.
	_, err := tx.Exec("UPDATE workspace_setting_versions SET revision=revision WHERE 0")
	return err
}
