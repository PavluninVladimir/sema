package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	modelSettingsVersion = 1
	modelSettingsBaseKey = "models.transfer_baseline"
	modelActiveKey       = "llm.active"
	modelRoleRestKey     = "roles.rest_min"
)

type modelSettingsTransfer struct {
	Version   int                     `json:"version"`
	Models    []modelTransferModel    `json:"models,omitempty"`
	Providers []modelTransferProvider `json:"providers,omitempty"`
	Roles     []modelTransferRole     `json:"roles,omitempty"`
	Options   modelTransferOptions    `json:"options"`
}

type modelTransferModel struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Endpoint string `json:"endpoint,omitempty"`
	Model    string `json:"model,omitempty"`
	Vision   bool   `json:"vision,omitempty"`
	Search   bool   `json:"search,omitempty"`
	Hears    bool   `json:"hears,omitempty"`
	Context  int    `json:"context,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
}

type modelTransferProvider struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	NeedKey  bool   `json:"need_key,omitempty"`
	Catalog  bool   `json:"catalog,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
}

type modelTransferRole struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Spare   string `json:"spare"`
	Timeout int    `json:"timeout"`
}

type modelTransferOptions struct {
	Active   string `json:"active,omitempty"`
	Spare    string `json:"spare,omitempty"`
	MaxOut   *int   `json:"max_out,omitempty"`
	RestMins *int   `json:"role_rest_minutes,omitempty"`
}

func modelTransferEndpoint(kind, raw string) string {
	switch kind {
	case "anthropic":
		if raw == "" {
			raw = "https://api.anthropic.com"
		}
	case "perplexity":
		if raw == "" {
			raw = "https://api.perplexity.ai"
		}
	case "openai":
	default:
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || llm.HostIsHome(raw) {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsPrivate() || !ip.IsGlobalUnicast() || ip.IsLoopback() {
			return ""
		}
	} else if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return ""
	}
	return strings.TrimRight(raw, "/")
}

func modelTransferPreset(kind, endpoint string) bool {
	for _, p := range seedProviders {
		if p.Kind == kind && modelTransferEndpoint(p.Kind, p.BaseURL) == endpoint {
			return true
		}
	}
	return false
}

func decodeModelSettings(data []byte) (modelSettingsTransfer, error) {
	var input modelSettingsTransfer
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || dec.Decode(new(any)) != io.EOF || input.Version != modelSettingsVersion {
		return modelSettingsTransfer{}, errors.New("неподдерживаемый формат настроек моделей")
	}
	return input, nil
}

func modelTransferSafeName(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && s != "new" && s != roleNoneName &&
		!strings.HasPrefix(s, "provider:") && !strings.ContainsAny(s, "~\r\n\x00")
}

// ExportModelSettings packs explicit model configuration. File and environment
// credentials, CLI commands, local URLs, machine trust, and usage history stay local.
func (e *Engine) ExportModelSettings(includeKeys bool) ([]byte, error) {
	out := modelSettingsTransfer{Version: modelSettingsVersion}
	models, err := e.userModelsE()
	if err != nil {
		return nil, errors.New("список моделей повреждён")
	}
	for name, c := range e.conf.LLM.Providers {
		if !slices.ContainsFunc(models, func(m ModelConf) bool { return m.Name == name }) && !e.removedModels()[name] {
			models = append(models, ModelConf{Name: name, Type: c.Type, BaseURL: c.BaseURL, Model: c.Model})
		}
	}
	for _, c := range models {
		if !modelTransferSafeName(c.Name) || e.secretMask(c.Name) != "" {
			continue
		}
		m := modelTransferModel{Name: c.Name}
		if endpoint := modelTransferEndpoint(c.Type, c.BaseURL); endpoint != "" && e.secretMask(endpoint+"\n"+c.Model) == "" {
			m = modelTransferModel{Name: c.Name, Type: c.Type, Endpoint: endpoint, Model: c.Model,
				Vision: c.Vision, Search: c.Search, Hears: c.Hears, Context: c.Context}
			if includeKeys && modelTransferPreset(c.Type, endpoint) {
				m.APIKey = c.APIKey
			}
		}
		out.Models = append(out.Models, m)
	}
	slices.SortFunc(out.Models, func(a, b modelTransferModel) int { return strings.Compare(a.Name, b.Name) })

	catalog, _, err := e.modelTransferCatalog()
	if err != nil {
		return nil, err
	}
	for _, p := range catalog {
		endpoint := modelTransferEndpoint(p.Kind, p.BaseURL)
		if endpoint == "" || !modelTransferSafeName(p.Name) || e.secretMask(p.Name+"\n"+endpoint) != "" {
			continue
		}
		var key string
		if includeKeys && modelTransferPreset(p.Kind, endpoint) {
			key = e.ProviderKey(p.Name)
		}
		// Presets are already available on a clean target.
		if preset, ok := seedProvider(p.Name); ok && p == preset && key == "" {
			continue
		}
		out.Providers = append(out.Providers, modelTransferProvider{p.Name, p.Kind, endpoint, p.NeedKey, p.Catalog, key})
	}
	slices.SortFunc(out.Providers, func(a, b modelTransferProvider) int { return strings.Compare(a.Name, b.Name) })

	roleRaw := e.store.Setting(rolesKey, "")
	var roles []Role
	if err := modelTransferRead(roleRaw, &roles); err != nil {
		return nil, err
	}
	for _, r := range roles {
		if slices.Contains(roleNames, r.Name) && e.secretMask(r.Model+"\n"+r.Spare) == "" {
			out.Roles = append(out.Roles, modelTransferRole{r.Name, r.Model, r.Spare, r.Timeout})
		}
	}
	slices.SortFunc(out.Roles, func(a, b modelTransferRole) int { return strings.Compare(a.Name, b.Name) })
	out.Options = modelTransferOptions{
		Active: e.store.Setting(modelActiveKey, e.conf.LLM.Active), Spare: e.store.Setting(defaultSpareKey, ""),

		RestMins: modelTransferInt(e.store.Setting(modelRoleRestKey, ""), 1),
	}
	if v, ok := e.store.ConfiguredSettingInt(modelsMaxOutputDef); ok {
		out.Options.MaxOut = &v
	}
	if e.secretMask(out.Options.Active) != "" {
		out.Options.Active = ""
	}
	if e.secretMask(out.Options.Spare) != "" {
		out.Options.Spare = ""
	}
	return json.Marshal(out)
}

func modelTransferInt(raw string, lower int) *int {
	v, err := strconv.Atoi(raw)
	if err != nil || v < lower {
		return nil
	}
	return &v
}

func modelTransferRead(raw string, target any) error {
	if raw != "" && json.Unmarshal([]byte(raw), target) != nil {
		return errors.New("локальные настройки моделей повреждены")
	}
	return nil
}

func (e *Engine) modelTransferCatalog() ([]ProviderConf, string, error) {
	raw := e.store.Setting(providersKey, "")
	if raw == "" {
		return append([]ProviderConf(nil), seedProviders...), raw, nil
	}
	var catalog []ProviderConf
	err := modelTransferRead(raw, &catalog)
	return catalog, raw, err
}

type modelSettingsPlan struct {
	changes     []store.SettingChange
	keys        map[string]string
	vacantKeys  []string
	lines       []string
	conflicts   int
	unavailable int
	missingKeys int
}

func (p *modelSettingsPlan) setting(key, before, after string) {
	p.changes = append(p.changes, store.SettingChange{Key: key, Before: before, After: after})
}

func (p *modelSettingsPlan) collection(key, before string, value any, changed bool) error {
	if !changed {
		p.setting(key, before, before)
		return nil
	}
	raw, err := json.Marshal(value)
	if err == nil {
		p.setting(key, before, string(raw))
	}
	return err
}

// PreviewModelSettings reports the composition and local conflicts without
// exposing submitted names, endpoints, credentials or other input strings.
func (e *Engine) PreviewModelSettings(data []byte) ([]string, error) {
	input, err := decodeModelSettings(data)
	if err != nil {
		return nil, err
	}
	plan, err := e.planModelSettings(input, false)
	if err != nil {
		return nil, err
	}
	return plan.lines, nil
}

func (e *Engine) ApplyModelSettings(data []byte, allowKeys bool) error {
	input, err := decodeModelSettings(data)
	if err != nil {
		return err
	}
	plan, err := e.planModelSettings(input, allowKeys)
	if err != nil {
		return err
	}
	if err := e.store.CommitModelSettings(plan.changes, plan.keys, plan.vacantKeys); err != nil {
		return err
	}
	e.loadUserModels()
	return nil
}

func (e *Engine) planModelSettings(input modelSettingsTransfer, allowKeys bool) (*modelSettingsPlan, error) {
	p := &modelSettingsPlan{keys: make(map[string]string), lines: []string{}}
	catalog, providerRaw, err := e.modelTransferCatalog()
	if err != nil {
		return nil, err
	}
	originalCatalog := slices.Clone(catalog)
	catalog, providersChanged := e.planModelProviders(p, input.Providers, catalog, allowKeys)
	if err := p.collection(providersKey, providerRaw, catalog, providersChanged); err != nil {
		return nil, err
	}
	modelRaw := e.store.Setting(modelsKey, "")
	var models []ModelConf
	if err := modelTransferRead(modelRaw, &models); err != nil {
		return nil, err
	}
	removedRaw := e.store.Setting(removedModelsKey, "")
	p.setting(removedModelsKey, removedRaw, removedRaw)
	models, available, modelsChanged, err := e.planTransferModels(p, input.Models, models, catalog, originalCatalog, allowKeys)
	if err != nil {
		return nil, err
	}
	if err := p.collection(modelsKey, modelRaw, models, modelsChanged); err != nil {
		return nil, err
	}
	if err := e.planModelRoutes(p, input, available); err != nil {
		return nil, err
	}
	for _, part := range []struct {
		n     int
		label string
	}{
		{len(input.Providers), "Подключения провайдеров"}, {len(input.Models), "Модели"}, {len(input.Roles), "Роли"},
		{p.conflicts, "Сохранятся локальные значения при конфликте"},
		{p.unavailable, "Пропущенные ссылки и подключения: не настроены, локальные или недоступны на этом устройстве"},
		{p.missingKeys, "Модели, которым может понадобиться ключ"},
	} {
		if part.n > 0 {
			p.lines = append(p.lines, fmt.Sprintf("%s — %d", part.label, part.n))
		}
	}
	for _, option := range []struct {
		set   bool
		label string
	}{
		{input.Options.Active != "", "Основная модель"},
		{input.Options.Spare != "", "Запасная модель"},
		{input.Options.MaxOut != nil, "Лимит токенов ответа"},
		{input.Options.RestMins != nil, "Передышка роли после ошибки"},
	} {
		if option.set {
			p.lines = append(p.lines, option.label)
		}
	}
	if slices.ContainsFunc(input.Models, func(m modelTransferModel) bool { return m.APIKey != "" }) ||
		slices.ContainsFunc(input.Providers, func(m modelTransferProvider) bool { return m.APIKey != "" }) {
		p.lines = append(p.lines, "В пакете есть ключи моделей")
	}
	return p, nil
}
