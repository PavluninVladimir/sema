package engine

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errFullProfileModels = errors.New("Часть настроек моделей требует проверки на принимающей стороне")

func fullProfileModelGroup(name string) bool {
	return strings.HasPrefix(name, "model/") || strings.HasPrefix(name, "model-provider/")
}

func (e *Engine) fullProfileModelSnapshot(selected string) (store.FullProfileSnapshot, error) {
	out := store.FullProfileSnapshot{Groups: make(map[string]json.RawMessage)}
	data, err := e.ExportModelSettings(true)
	if err != nil {
		return out, errFullProfileModels
	}
	input, err := decodeModelSettings(data)
	if err != nil {
		return out, errFullProfileModels
	}
	models, err := e.userModelsE()
	if err != nil {
		return out, errFullProfileModels
	}
	user := make(map[string]bool, len(models))
	for _, model := range models {
		user[model.Name] = true
	}
	for _, model := range input.Models {
		key := "model/" + model.Name
		if !user[model.Name] || model.Endpoint == "" || (selected != "" && selected != key) {
			continue
		}
		raw, err := json.Marshal(modelSettingsTransfer{Version: modelSettingsVersion, Models: []modelTransferModel{model}})
		if err != nil {
			return out, errFullProfileModels
		}
		out.Groups[key] = raw
	}
	for _, provider := range input.Providers {
		key := "model-provider/" + provider.Name
		if selected != "" && selected != key {
			continue
		}
		raw, err := json.Marshal(modelSettingsTransfer{Version: modelSettingsVersion, Providers: []modelTransferProvider{provider}})
		if err != nil {
			return out, errFullProfileModels
		}
		out.Groups[key] = raw
	}
	return out, nil
}

func (e *Engine) fullProfileRevisions() (map[string]string, error) {
	revisions, err := e.store.FullProfileRevisions(e.FilesDir())
	if err != nil {
		return nil, err
	}
	models, err := e.fullProfileModelSnapshot("")
	if err != nil {
		return nil, err
	}
	for name, revision := range models.Revisions() {
		revisions[name] = revision
	}
	return revisions, nil
}

func (e *Engine) fullProfileGroup(group string) (store.FullProfileSnapshot, error) {
	if fullProfileModelGroup(group) {
		return e.fullProfileModelSnapshot(group)
	}
	return e.store.FullProfileGroup(group, e.FilesDir())
}

func (e *Engine) applyFullProfileGroup(group, base string, data json.RawMessage) error {
	if !fullProfileModelGroup(group) {
		return e.store.ApplyFullProfileSnapshot(map[string]string{group: base}, store.FullProfileSnapshot{
			Groups: map[string]json.RawMessage{group: data},
		}, e.FilesDir())
	}
	return e.applyFullProfileModelGroup(group, base, data, e.store.CommitModelSettings)
}

func (e *Engine) applyFullProfileModelGroup(group, base string, data json.RawMessage, commit func([]store.SettingChange, map[string]string, []string) error) error {
	current, err := e.fullProfileModelSnapshot(group)
	if err != nil {
		return err
	}
	incoming := store.FullProfileSnapshot{Groups: map[string]json.RawMessage{group: data}}
	rev := current.Revisions()[group]
	if rev == incoming.Revisions()[group] {
		return nil
	}
	// Существующий перенос заполняет незанятые модели и ключи. Для замены
	// подключения или секрета требуется отдельно разрешить конфликт.
	if rev != base || string(data) == "null" {
		return store.ErrFullProfileConflict
	}
	item, err := decodeModelSettings(data)
	if err != nil || !validFullProfileModelGroup(group, item) {
		return errFullProfileModels
	}
	plan, err := e.planModelSettings(item, true)
	if err != nil || plan.conflicts != 0 || plan.unavailable != 0 {
		return store.ErrFullProfileConflict
	}
	hasChanges := len(plan.keys) != 0
	for _, change := range plan.changes {
		if change.Key == modelsKey || change.Key == providersKey {
			hasChanges = hasChanges || change.Before != change.After
		}
	}
	if !hasChanges {
		return store.ErrFullProfileConflict
	}
	if err := commit(plan.changes, plan.keys, plan.vacantKeys); err != nil {
		return store.ErrFullProfileConflict
	}
	e.loadUserModels()
	imported, err := e.fullProfileModelSnapshot(group)
	if err != nil || imported.Revisions()[group] != incoming.Revisions()[group] {
		return store.ErrFullProfileConflict
	}
	return nil
}

func validFullProfileModelGroup(group string, data modelSettingsTransfer) bool {
	if len(data.Roles) != 0 || data.Options != (modelTransferOptions{}) {
		return false
	}
	switch {
	case strings.HasPrefix(group, "model/"):
		return len(data.Models) == 1 && len(data.Providers) == 0 &&
			group == "model/"+data.Models[0].Name && !strings.HasPrefix(data.Models[0].APIKey, "enc:v1:")
	case strings.HasPrefix(group, "model-provider/"):
		return len(data.Providers) == 1 && len(data.Models) == 0 &&
			group == "model-provider/"+data.Providers[0].Name && !strings.HasPrefix(data.Providers[0].APIKey, "enc:v1:")
	}
	return false
}
