package engine

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (e *Engine) planModelProviders(p *modelSettingsPlan, incoming []modelTransferProvider, catalog []ProviderConf, allowKeys bool) ([]ProviderConf, bool) {
	changed := false
	seen := make(map[string]bool)
	for _, v := range incoming {
		if seen[v.Name] {
			p.conflicts++
			continue
		}
		seen[v.Name] = true
		endpoint := modelTransferEndpoint(v.Kind, v.Endpoint)
		if v.Endpoint == "" || endpoint != v.Endpoint || !modelTransferSafeName(v.Name) {
			p.unavailable++
			continue
		}
		i := slices.IndexFunc(catalog, func(c ProviderConf) bool { return c.Name == v.Name })
		if i >= 0 {
			d := catalog[i]
			if d.Kind != v.Kind || modelTransferEndpoint(d.Kind, d.BaseURL) != endpoint {
				p.conflicts++
				continue
			}
			if d.NeedKey != v.NeedKey || d.Catalog != v.Catalog {
				p.conflicts++
			}
		} else {
			// A receiving installation must recognize a new endpoint as a
			// preset. An unrecognized provider needs setting up independently.
			if !modelTransferPreset(v.Kind, endpoint) || e.store.SecretExists(providerSecret(v.Name)) ||
				e.store.SecretExists(providerSecret(endpoint)) {
				p.unavailable++
				continue
			}
			p.vacantKeys = append(p.vacantKeys, providerSecret(v.Name), providerSecret(endpoint))
			catalog = append(catalog, ProviderConf{Name: v.Name, Kind: v.Kind, BaseURL: endpoint, NeedKey: v.NeedKey, Catalog: v.Catalog})
			changed = true
		}
		if strings.TrimSpace(v.APIKey) != "" {
			if e.store.SecretExists(providerSecret(v.Name)) || !modelTransferPreset(v.Kind, endpoint) {
				p.conflicts++
			} else if allowKeys {
				p.keys[providerSecret(v.Name)] = v.APIKey
			}
		}
	}
	return catalog, changed
}

func (e *Engine) planTransferModels(p *modelSettingsPlan, incoming []modelTransferModel, models []ModelConf, catalog, originalCatalog []ProviderConf, allowKeys bool) ([]ModelConf, map[string]ModelConf, bool, error) {
	available := make(map[string]ModelConf)
	seen := make(map[string]bool)
	removed := e.removedModels()
	changed := false
	for _, v := range incoming {
		if seen[v.Name] {
			return nil, nil, false, errors.New("повтор модели в переносимых настройках")
		}
		seen[v.Name] = true
		endpoint := modelTransferEndpoint(v.Type, v.Endpoint)
		if !modelTransferSafeName(v.Name) || endpoint == "" || endpoint != v.Endpoint || strings.TrimSpace(v.Model) == "" || v.Context < 0 {
			p.unavailable++
			continue
		}
		if removed[v.Name] {
			p.conflicts++
			continue
		}
		provider := providerOf(catalog, v.Type, v.Endpoint)
		providerIndex := slices.IndexFunc(catalog, func(c ProviderConf) bool { return c.Name == provider })
		known := modelTransferPreset(v.Type, v.Endpoint)
		approved := known || slices.ContainsFunc(originalCatalog, func(c ProviderConf) bool {
			return c.Kind == v.Type && modelTransferEndpoint(c.Kind, c.BaseURL) == endpoint
		})

		i := slices.IndexFunc(models, func(c ModelConf) bool { return c.Name == v.Name })
		local := ModelConf{}
		fromConfig := false
		switch {
		case i >= 0:
			local = models[i]
		case e.hasProvider(v.Name):
			c, ok := e.conf.LLM.Providers[v.Name]
			if !ok {
				p.conflicts++
				continue
			}
			local = ModelConf{Name: v.Name, Type: c.Type, BaseURL: c.BaseURL, Model: c.Model, APIKey: c.Key()}
			fromConfig = true
		case approved:
			local = ModelConf{Name: v.Name, Type: v.Type, BaseURL: v.Endpoint, Model: v.Model,
				Vision: v.Vision, Search: v.Search || v.Type == "perplexity", Hears: v.Hears, Context: v.Context}
		default:
			p.unavailable++
			continue
		}
		if local.Type != v.Type || modelTransferEndpoint(local.Type, local.BaseURL) != endpoint || local.Model != v.Model {
			p.conflicts++
			continue
		}
		if strings.TrimSpace(v.APIKey) != "" {
			localGroup := providerOf(originalCatalog, local.Type, local.BaseURL)
			if local.APIKey != "" || fromConfig || !known || (i >= 0 && e.store.SecretExists(providerSecret(localGroup))) {
				p.conflicts++
			} else if allowKeys {
				key, err := e.store.SealModelTransferKey(v.APIKey)
				if err != nil {
					return nil, nil, false, err
				}
				local.APIKey = key
				if i >= 0 {
					models[i] = local
					changed = true
				}
			}
		}
		if i < 0 && !fromConfig {
			models = append(models, local)
			changed = true
		}
		available[v.Name] = local
		if providerIndex >= 0 && catalog[providerIndex].NeedKey && local.APIKey == "" &&
			p.keys[providerSecret(provider)] == "" && e.ProviderKey(provider) == "" {
			p.missingKeys++
		}
	}
	return models, available, changed, nil
}

func (e *Engine) planModelRoutes(p *modelSettingsPlan, input modelSettingsTransfer, available map[string]ModelConf) error {
	roleRaw := e.store.Setting(rolesKey, "")
	var roles []Role
	if err := modelTransferRead(roleRaw, &roles); err != nil {
		return err
	}
	baselineRaw := e.store.Setting(modelSettingsBaseKey, "")
	var baseline map[string]string
	if err := modelTransferRead(baselineRaw, &baseline); err != nil {
		return err
	}
	if baseline == nil {
		baseline = make(map[string]string)
	}
	roleExists := func(role, name string) bool {
		if name == "" || name == roleNoneName {
			return true
		}
		c, ok := available[name]
		return ok && (role != RoleTranscribe || c.CanHear())
	}
	accept := func(key, local, incoming string) bool {
		if local != "" && local != incoming && baseline[key] != local {
			p.conflicts++
			return false
		}
		baseline[key] = incoming
		return true
	}
	changed := false
	seenRoles := make(map[string]bool)
	for _, r := range input.Roles {
		if seenRoles[r.Name] {
			return errors.New("повтор роли в переносимых настройках")
		}
		seenRoles[r.Name] = true
		if !slices.Contains(roleNames, r.Name) || r.Timeout <= 0 ||
			int64(r.Timeout) > int64((1<<63-1)/time.Second) ||
			!roleExists(r.Name, r.Model) || !roleExists(r.Name, r.Spare) {
			p.unavailable++
			continue
		}
		i := slices.IndexFunc(roles, func(c Role) bool { return c.Name == r.Name })
		next, _ := json.Marshal(r)
		if i < 0 {
			accept("role:"+r.Name, "", string(next))
			roles = append(roles, Role{Name: r.Name, Model: r.Model, Spare: r.Spare, Timeout: r.Timeout})
			changed = true
			continue
		}
		c := &roles[i]
		prev, _ := json.Marshal(modelTransferRole{c.Name, c.Model, c.Spare, c.Timeout})
		if accept("role:"+r.Name, string(prev), string(next)) && string(prev) != string(next) {
			c.Model, c.Spare, c.Timeout = r.Model, r.Spare, r.Timeout
			changed = true
		}
	}
	if err := p.collection(rolesKey, roleRaw, roles, changed); err != nil {
		return err
	}

	active := e.store.Setting(modelActiveKey, "")
	nextActive := active
	if m, ok := available[input.Options.Active]; ok && TextCandidate(m.Type, m.BaseURL, m.Model) {
		confActive := active
		if confActive == "" {
			confActive = e.conf.LLM.Active
		}
		if accept(modelActiveKey, confActive, input.Options.Active) {
			nextActive = input.Options.Active
		}
	} else if input.Options.Active != "" {
		p.unavailable++
	}
	p.setting(modelActiveKey, active, nextActive)

	spare := e.store.Setting(defaultSpareKey, "")
	nextSpare := spare
	if name := input.Options.Spare; name != "" {
		m, ok := available[name]
		if name != roleNoneName && (!ok || name == nextActive || !TextCandidate(m.Type, m.BaseURL, m.Model)) {
			p.unavailable++
		} else if accept(defaultSpareKey, spare, name) {
			nextSpare = name
		}
	}
	p.setting(defaultSpareKey, spare, nextSpare)

	for _, opt := range []struct {
		key   string
		value *int
		min   int
	}{
		{modelsMaxOutputKey, input.Options.MaxOut, 0},
		{modelRoleRestKey, input.Options.RestMins, 1},
	} {
		local := e.store.Setting(opt.key, "")
		next := local
		if opt.value != nil {
			if *opt.value < opt.min || (opt.key == modelRoleRestKey && int64(*opt.value) > int64((1<<63-1)/time.Minute)) {
				p.unavailable++
			} else if v := strconv.Itoa(*opt.value); accept(opt.key, local, v) {
				next = v
			}
		}
		p.setting(opt.key, local, next)
	}
	return p.collection(modelSettingsBaseKey, baselineRaw, baseline, len(baseline) != 0)
}
