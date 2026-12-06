package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// RemoveProviderConnection удаляет выбранное подключение. Встроенный
// пресет остаётся в справочнике, чтобы провайдера можно было подключить снова.
func (e *Engine) RemoveProviderConnection(group string) error {
	if strings.TrimSpace(group) == "" {
		return fmt.Errorf("выберите провайдера")
	}
	if group == TypeSafeProvider {
		e.jevMu.Lock()
		defer e.jevMu.Unlock()
	}
	e.Providers() // справочник может пополниться при чтении
	catalogRaw := e.store.Setting(providersKey, "")
	var catalog []ProviderConf
	if err := json.Unmarshal([]byte(catalogRaw), &catalog); err != nil {
		return fmt.Errorf("справочник провайдеров повреждён: %w", err)
	}
	modelsRaw := e.store.Setting(modelsKey, "")
	removedRaw := e.store.Setting(removedModelsKey, "")
	var models []json.RawMessage
	if modelsRaw != "" {
		if err := json.Unmarshal([]byte(modelsRaw), &models); err != nil {
			return fmt.Errorf("список моделей повреждён: %w", err)
		}
	}
	var removed []string
	if removedRaw != "" {
		if err := json.Unmarshal([]byte(removedRaw), &removed); err != nil {
			return fmt.Errorf("список удалённых моделей повреждён: %w", err)
		}
	}
	kept := make([]json.RawMessage, 0, len(models))
	names := make(map[string]bool)
	fromDB := make(map[string]bool, len(models))
	for _, raw := range models {
		var model ModelConf
		if err := json.Unmarshal(raw, &model); err != nil {
			return err
		}
		fromDB[model.Name] = true
		if providerGroup(providerOf(catalog, model.Type, model.BaseURL), model) == group {
			names[model.Name] = true
			continue
		}
		kept = append(kept, raw)
	}
	for name, conf := range e.conf.LLM.Providers {
		if fromDB[name] || slices.Contains(removed, name) {
			continue
		}
		model := ModelConf{Type: conf.Type, BaseURL: conf.BaseURL}
		if providerGroup(providerOf(catalog, model.Type, model.BaseURL), model) == group {
			names[name] = true
		}
	}

	index := slices.IndexFunc(catalog, func(p ProviderConf) bool { return p.Name == group })
	if index < 0 && len(names) == 0 {
		return nil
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
		for name := range names {
			removed = append(removed, name)
		}
		slices.Sort(removed)
		if err := update(&removedSetting, slices.Compact(removed)); err != nil {
			return err
		}
		if err := update(&modelsSetting, kept); err != nil {
			return err
		}
	}
	if _, preset := seedProvider(group); index >= 0 && !preset {
		if err := update(&catalogSetting, slices.Delete(slices.Clone(catalog), index, index+1)); err != nil {
			return err
		}
	}
	changes := []store.SettingChange{modelsSetting, removedSetting, catalogSetting}
	if group == TypeSafeProvider {
		policy := e.JevPolicy()
		if policy.Mode != JevOff {
			policySetting := store.SettingChange{Key: jevPolicyDef.Key, Before: e.store.SettingText(jevPolicyDef)}
			policy.Mode = JevOff
			if err := update(&policySetting, policy); err != nil {
				return err
			}
			changes = append(changes, policySetting)
		}
	}
	secrets := []string{providerSecret(group)}
	for _, suffix := range []string{":management", ":prices"} {
		// Имя ключа с суффиксом может принадлежать отдельной записи.
		if !slices.ContainsFunc(catalog, func(p ProviderConf) bool { return p.Name == group+suffix }) {
			secrets = append(secrets, providerSecret(group+suffix))
		}
	}
	e.modelMu.Lock()
	defer e.modelMu.Unlock()
	if err := e.store.ApplyProviderRemoval(changes, secrets...); err != nil {
		return err
	}
	for name := range names {
		delete(e.providers, name)
	}
	return nil
}
