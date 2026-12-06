package engine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// RemoveProviderConnection удаляет выбранное подключение. Встроенный
// пресет остаётся в справочнике, чтобы провайдера можно было подключить снова.
func (e *Engine) RemoveProviderConnection(group string) error {
	_, err := e.removeProviderModels(group, "")
	return err
}

// MissingProviderSelection связывает список из подтверждения с каталогом,
// по которому Сёма отметил модели пропавшими.
func (e *Engine) MissingProviderSelection(provider string) ([]string, string) {
	raw := e.store.Setting(seenKey+provider, "")
	seen, ok := decodeProviderCatalog(raw)
	if !ok {
		return nil, ""
	}
	names := e.goneAtProvider(provider, seen)
	if len(names) == 0 {
		return nil, ""
	}
	return names, missingSelectionID(raw, names)
}

func missingSelectionID(catalog string, names []string) string {
	raw, _ := json.Marshal(names)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(catalog+"\n"+string(raw))))
}

func (e *Engine) RemoveMissingProviderModels(provider, selection string) (int, error) {
	if selection == "" {
		return 0, fmt.Errorf("подтвердите список пропавших моделей")
	}
	return e.removeProviderModels(provider, selection)
}

func (e *Engine) removeProviderModels(group, selection string) (int, error) {
	if strings.TrimSpace(group) == "" {
		return 0, fmt.Errorf("выберите провайдера")
	}
	if selection == "" && group == TypeSafeProvider {
		e.jevMu.Lock()
		defer e.jevMu.Unlock()
	}
	var seenRaw string
	var available map[string]bool
	if selection != "" {
		seenRaw = e.store.Setting(seenKey+group, "")
		seen, ok := decodeProviderCatalog(seenRaw)
		if !ok {
			return 0, fmt.Errorf("для удаления пропавших моделей сначала обновите каталог")
		}
		available = make(map[string]bool, len(seen.Names))
		for _, name := range seen.Names {
			available[name] = true
		}
	}
	e.Providers() // справочник может пополниться при чтении
	catalogRaw := e.store.Setting(providersKey, "")
	var catalog []ProviderConf
	if err := json.Unmarshal([]byte(catalogRaw), &catalog); err != nil {
		return 0, fmt.Errorf("справочник провайдеров повреждён: %w", err)
	}
	modelsRaw := e.store.Setting(modelsKey, "")
	removedRaw := e.store.Setting(removedModelsKey, "")
	var models []json.RawMessage
	if modelsRaw != "" {
		if err := json.Unmarshal([]byte(modelsRaw), &models); err != nil {
			return 0, fmt.Errorf("список моделей повреждён: %w", err)
		}
	}
	var removed []string
	if removedRaw != "" {
		if err := json.Unmarshal([]byte(removedRaw), &removed); err != nil {
			return 0, fmt.Errorf("список удалённых моделей повреждён: %w", err)
		}
	}
	kept := make([]json.RawMessage, 0, len(models))
	names := make(map[string]bool)
	fromDB := make(map[string]bool, len(models))
	for _, raw := range models {
		var model ModelConf
		if err := json.Unmarshal(raw, &model); err != nil {
			return 0, err
		}
		fromDB[model.Name] = true
		provider := providerOf(catalog, model.Type, model.BaseURL)
		if (selection == "" && providerGroup(provider, model) == group) ||
			(selection != "" && provider == group && !available[model.Model]) {
			names[model.Name] = true
			continue
		}
		kept = append(kept, raw)
	}
	if selection == "" {
		for name, conf := range e.conf.LLM.Providers {
			if fromDB[name] || slices.Contains(removed, name) {
				continue
			}
			model := ModelConf{Type: conf.Type, BaseURL: conf.BaseURL}
			if providerGroup(providerOf(catalog, model.Type, model.BaseURL), model) == group {
				names[name] = true
			}
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)
	if selection != "" && (len(ordered) == 0 || missingSelectionID(seenRaw, ordered) != selection) {
		return 0, fmt.Errorf("список пропавших моделей изменился, обновите страницу и повторите удаление")
	}

	index := slices.IndexFunc(catalog, func(p ProviderConf) bool { return p.Name == group })
	if index < 0 && len(names) == 0 {
		return 0, nil
	}
	modelsSetting := store.SettingChange{Key: modelsKey, Before: modelsRaw, After: modelsRaw}
	removedSetting := store.SettingChange{Key: removedModelsKey, Before: removedRaw, After: removedRaw}
	catalogSetting := store.SettingChange{Key: providersKey, Before: catalogRaw, After: catalogRaw}
	update := func(change *store.SettingChange, after any) error {
		raw, err := json.Marshal(after)
		if err != nil {
			return err
		}
		change.After = string(raw)
		return nil
	}
	if len(names) > 0 {
		removed = append(removed, ordered...)
		slices.Sort(removed)
		if err := update(&removedSetting, slices.Compact(removed)); err != nil {
			return 0, err
		}
		if err := update(&modelsSetting, kept); err != nil {
			return 0, err
		}
	}
	if _, preset := seedProvider(group); selection == "" && index >= 0 && !preset {
		if err := update(&catalogSetting, slices.Delete(slices.Clone(catalog), index, index+1)); err != nil {
			return 0, err
		}
	}
	changes := []store.SettingChange{modelsSetting, removedSetting, catalogSetting}
	if selection != "" {
		changes = append(changes, store.SettingChange{Key: seenKey + group, Before: seenRaw, After: seenRaw})
	}
	if selection == "" && group == TypeSafeProvider {
		policy := e.JevPolicy()
		if policy.Mode != JevOff {
			policySetting := store.SettingChange{Key: jevPolicyDef.Key, Before: e.store.SettingText(jevPolicyDef)}
			policy.Mode = JevOff
			if err := update(&policySetting, policy); err != nil {
				return 0, err
			}
			changes = append(changes, policySetting)
		}
	}
	var secrets []string
	if selection == "" {
		secrets = []string{providerSecret(group)}
		for _, suffix := range []string{":management", ":prices"} {
			// Имя ключа с суффиксом может принадлежать отдельной записи.
			if !slices.ContainsFunc(catalog, func(p ProviderConf) bool { return p.Name == group+suffix }) {
				secrets = append(secrets, providerSecret(group+suffix))
			}
		}
	}
	e.modelMu.Lock()
	defer e.modelMu.Unlock()
	if err := e.store.ApplyProviderRemoval(changes, secrets...); err != nil {
		return 0, err
	}
	for name := range names {
		delete(e.providers, name)
	}
	return len(names), nil
}
