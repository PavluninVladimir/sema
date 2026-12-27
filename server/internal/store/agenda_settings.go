package store

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Политика применяется ядром до выдачи строк общему окну. Версия охватывает
// также режим моделей, чтобы поздний ответ не смягчал политику профиля.
var agendaPreferences = Careful(DefText("agenda.preferences", ""))

type AgendaRoute struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type AgendaSettings struct {
	Mode       string        `json:"mode"`
	Visibility string        `json:"visibility"`
	Tasks      bool          `json:"tasks"`
	Routes     []AgendaRoute `json:"routes"`
}

func (a AgendaSettings) Valid() bool {
	return slices.Contains([]string{ProfileNormal, ProfileLocal, ProfileHybrid}, a.Mode) &&
		slices.Contains([]string{"hidden", "busy", "details"}, a.Visibility) && (a.Mode != ProfileLocal || len(a.Routes) == 0)
}

func (s *Store) AgendaSettings() (AgendaSettings, string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AgendaSettings{}, "", err
	}
	defer tx.Rollback()
	profile, err := currentSetting(tx, ProfileMode.Key)
	if err != nil {
		return AgendaSettings{}, "", err
	}
	prefs, err := currentSetting(tx, agendaPreferences.Key)
	if err != nil {
		return AgendaSettings{}, "", err
	}
	a := AgendaSettings{Visibility: "hidden", Routes: []AgendaRoute{}}
	if prefs.raw.Valid && json.Unmarshal([]byte(prefs.raw.String), &a) != nil {
		return AgendaSettings{}, "", ErrSettingsFormat
	}
	a.Mode = ProfileMode.Default
	if profile.raw.Valid {
		a.Mode = profile.raw.String
	}
	if a.Mode == ProfileLocal || a.Routes == nil {
		a.Routes = []AgendaRoute{}
	}
	if !a.Valid() {
		return AgendaSettings{}, "", ErrSettingsFormat
	}
	return a, fmt.Sprintf("%d-%d", profile.rev, prefs.rev), nil
}

func (s *Store) SaveAgendaSettings(a AgendaSettings, revision string) error {
	if !a.Valid() {
		return ErrSettingsFormat
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockSettingVersions(tx); err != nil {
		return err
	}
	profile, err := currentSetting(tx, ProfileMode.Key)
	if err != nil {
		return err
	}
	prefs, err := currentSetting(tx, agendaPreferences.Key)
	if err != nil {
		return err
	}
	if revision != fmt.Sprintf("%d-%d", profile.rev, prefs.rev) {
		return ErrSettingsStale
	}
	var changes []SettingChange
	if a.Mode != profile.raw.String {
		changes = append(changes, SettingChange{Key: ProfileMode.Key, Before: profile.raw.String, After: a.Mode})
	}
	a.Mode = ""
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if string(raw) != prefs.raw.String {
		changes = append(changes, SettingChange{Key: agendaPreferences.Key, Before: prefs.raw.String, After: string(raw), secret: true})
	}
	return s.commitSettingChanges(tx, changes, nil)
}
