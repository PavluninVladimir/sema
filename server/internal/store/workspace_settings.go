package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

var (
	ErrSettingsFormat = errors.New("проверьте версию формы, область и значения полей")
	ErrSettingsStale  = errors.New("настройки изменились. Сверьте значения и повторите сохранение")
)

type WorkspaceSetting struct {
	Key       string   `json:"key"`
	Kind      string   `json:"kind"`
	Scope     string   `json:"scope"`
	Revision  int64    `json:"revision"`
	Defined   bool     `json:"defined"`
	Value     *string  `json:"value,omitempty"`
	Effective *string  `json:"effective,omitempty"`
	Source    string   `json:"source"`
	Options   []string `json:"options,omitempty"`
	Min       int      `json:"min,omitempty"`
	Max       int      `json:"max,omitempty"`
	Locked    bool     `json:"locked"`
	Reason    string   `json:"reason,omitempty"`
}

type WorkspaceEdit struct {
	Key      string  `json:"key"`
	Expected *int64  `json:"expected"`
	Value    *string `json:"value,omitempty"`
	Reset    bool    `json:"reset,omitempty"`
}
type WorkspaceForm struct {
	Schema  int             `json:"schema"`
	Scope   string          `json:"scope"`
	Changes []WorkspaceEdit `json:"changes"`
}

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

// Включаем запись только там, где Check описывает весь контракт сохранения.
// Составные формы и параметры со специальной активацией остаются на своём экране.
func canEditWorkspaceSetting(key string) bool {
	switch key {
	case "agents.off_notify_s", "chats.nudge_after_min", "chats.nudge_max", "notify.counter_all", "push.ttl_min", "push.ttl_alert_min", "push.sticky_alert":
		return true
	}
	return false
}

type settingState struct {
	raw sql.NullString
	rev int64
}

func workspaceSetting(d SettingDef, st settingState) WorkspaceSetting {
	v := WorkspaceSetting{Key: d.Key, Kind: d.Kind, Scope: "instance", Revision: st.rev, Defined: st.raw.Valid, Source: "default", Min: d.Min, Max: d.Max}
	if v.Defined {
		v.Source = "instance"
	}
	if d.Kind == SettingFlag {
		v.Options = []string{"0", "1"}
	}
	_, hidden := valueForLog(d.Key, st.raw.String, false)
	if d.Careful || hidden || d.Kind == SettingText || nameSmellsSecret(d.Key) {
		v.Locked = true
		v.Reason = "Значение скрыто. Используйте профильный раздел на сервере."
		return v
	}
	if !canEditWorkspaceSetting(d.Key) {
		v.Locked = true
		v.Reason = "Измените параметр в профильном разделе."
	}
	if st.raw.Valid {
		if raw, err := d.Check(st.raw.String); err == nil {
			v.Value = &raw
		}
	}
	var effective string
	switch d.Kind {
	case SettingPositive, SettingCount:
		effective = strconv.Itoa(d.readNumber(st.raw.String))
	case SettingFlag:
		effective = flagValue(d.readFlag(st.raw.String))
	default:
		v.Locked = true
		v.Reason = "Эта версия клиента не поддерживает параметр."
		return v
	}
	v.Effective = &effective
	return v
}

func settingsOwner(tx *sql.Tx, t *APIToken, space string) error {
	m, _, err := membership(tx, t, space)
	if err != nil || space == "" || m.Role != workspace.Owner {
		return ErrWorkspaceAccess
	}
	return nil
}

func (s *Store) WorkspaceSettings(t *APIToken, space string) ([]WorkspaceSetting, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = settingsOwner(tx, t, space); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT v.key,v.revision,s.value FROM workspace_setting_versions v LEFT JOIN settings s ON s.key=v.key ORDER BY v.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []WorkspaceSetting
	for rows.Next() {
		var key string
		var state settingState
		if err := rows.Scan(&key, &state.rev, &state.raw); err != nil {
			return nil, err
		}
		if def, ok := LookupSetting(key); ok {
			items = append(items, workspaceSetting(def, state))
		}
	}
	return items, rows.Err()
}

func currentSetting(tx interface{ QueryRow(string, ...any) *sql.Row }, key string) (settingState, error) {
	var state settingState
	err := tx.QueryRow(`SELECT v.revision,s.value FROM workspace_setting_versions v LEFT JOIN settings s ON s.key=v.key WHERE v.key=?`, key).Scan(&state.rev, &state.raw)
	return state, err
}

// ApplyWorkspaceForm не доверяет признакам доступности из документа клиента.
// При конфликте выдаются только текущие открытые поля с несовпавшей ревизией.
func (s *Store) ApplyWorkspaceForm(t *APIToken, space string, form WorkspaceForm, preview bool) ([]WorkspaceSetting, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if !preview {
		// Взять право записи до чтения ревизий, включая параллельный старый путь.
		if err = lockSettingVersions(tx); err != nil {
			return nil, err
		}
	}
	if err = settingsOwner(tx, t, space); err != nil {
		return nil, err
	}
	if form.Schema != 1 || form.Scope != "instance" || len(form.Changes) == 0 {
		return nil, ErrSettingsFormat
	}
	seen := map[string]bool{}
	changes := []SettingChange{}
	result := []WorkspaceSetting{}
	conflict := []WorkspaceSetting{}
	for _, edit := range form.Changes {
		d, ok := LookupSetting(edit.Key)
		if !ok || seen[edit.Key] || edit.Expected == nil || *edit.Expected < 0 || edit.Reset == (edit.Value != nil) {
			return nil, ErrSettingsFormat
		}
		seen[edit.Key] = true
		state, err := currentSetting(tx, d.Key)
		if err != nil {
			return nil, err
		}
		field := workspaceSetting(d, state)
		if field.Locked {
			return nil, ErrWorkspaceAccess
		}
		if state.rev != *edit.Expected {
			conflict = append(conflict, field)
			continue
		}
		next := sql.NullString{}
		if !edit.Reset {
			value, err := d.Check(*edit.Value)
			if err != nil {
				return nil, ErrSettingsFormat
			}
			next = sql.NullString{String: value, Valid: true}
		}
		if state.raw != next {
			changes = append(changes, SettingChange{Key: d.Key, Before: state.raw.String, After: next.String, Removed: edit.Reset, Who: "владелец", From: "workspace.settings"})
		}
		result = append(result, workspaceSetting(d, settingState{raw: next, rev: state.rev}))
	}
	if len(conflict) > 0 {
		return conflict, ErrSettingsStale
	}
	if preview {
		return result, nil
	}
	if err = s.commitSettingChanges(tx, changes, result); err != nil {
		return nil, err
	}
	return result, nil
}

// Общая транзакция реестра. Доступ проверен соответствующим обработчиком.
func (s *Store) commitSettingChanges(tx *sql.Tx, changes []SettingChange, result []WorkspaceSetting) error {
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
	for i := range result {
		state, err := currentSetting(tx, result[i].Key)
		if err != nil {
			return err
		}
		result[i].Revision = state.rev
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, change := range changes {
		s.bumpSetting(change.Key)
	}
	return nil
}

type WorkspaceSettingRecord struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	At      string `json:"at"`
	Removed bool   `json:"removed"`
}

func (s *Store) WorkspaceSettingHistory(t *APIToken, space, key string) ([]WorkspaceSettingRecord, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = settingsOwner(tx, t, space); err != nil {
		return nil, err
	}
	if _, ok := LookupSetting(key); !ok {
		return nil, ErrSettingsFormat
	}
	rows, err := tx.Query("SELECT id,key,at,removed FROM settings_log WHERE key=? ORDER BY id DESC LIMIT ?", key, keepSettingsLogPerKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceSettingRecord{}
	for rows.Next() {
		var r WorkspaceSettingRecord
		if err := rows.Scan(&r.ID, &r.Key, &r.At, &r.Removed); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// WorkspaceSettingsChanged возвращает сигнал следующей записи в реестр.
// Канал общий для ожидающих клиентов одной базы. Не передаём имена ключей
// и не посылаем событие в общую ленту экранов других пользователей.
func (s *Store) WorkspaceSettingsChanged() <-chan struct{} {
	s.verMu.Lock()
	defer s.verMu.Unlock()
	if s.settingsChanged == nil {
		s.settingsChanged = make(chan struct{})
	}
	return s.settingsChanged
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
