package api

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

// A template has no credentials. Resolve the exact endpoint before looking up a key.
func (s *Server) connectAddress(req actionRequest, key string) (string, error) {
	raw := strings.TrimSpace(req.Params["base_url"])
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?# \t\r\n") || strings.ContainsAny(u.Path, "\r\n\t") {
		return "", fmt.Errorf("укажите адрес API с http:// или https:// без пароля и параметров")
	}
	base := strings.TrimRight(u.String(), "/")
	for _, suffix := range []string{"/chat/completions", "/models"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	p := engine.ProviderConf{Name: "API · " + base, Kind: "openai", BaseURL: base, Catalog: true}
	known := false
	for _, existing := range s.eng.Providers() {
		if existing.Kind == p.Kind && strings.TrimRight(existing.BaseURL, "/") == base {
			p = existing
			known = true
			break
		}
		if existing.Name == p.Name {
			return "", fmt.Errorf("это имя провайдера уже занято")
		}
	}
	label := strings.TrimSpace(req.Params["provider_label"])
	if label != "" {
		if err := s.providerLabel(&p, label); err != nil {
			return "", err
		}
	}
	if known && key == "" {
		key = s.eng.ProviderKey(p.Name)
	}
	id := strings.TrimSpace(req.Params["custom_model"])
	if len(id) > 512 || strings.ContainsAny(id, "\r\n\t") {
		return "", fmt.Errorf("проверьте идентификатор модели")
	}
	models := []engine.CatalogModel{{ID: id}}
	if id == "" {
		ctx := req.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		models, err = s.eng.Catalog(ctx, p, key)
		if err != nil {
			return "", fmt.Errorf("список моделей недоступен (%w). Проверьте адрес и ключ или укажите идентификатор модели", err)
		}
		if len(models) == 0 {
			return "", fmt.Errorf("список пуст. Укажите идентификатор модели")
		}
	}
	if !known || label != "" {
		if err = s.eng.AddProvider(p); err != nil {
			return "", err
		}
	}
	if err = s.connectAll(catalogState{Provider: p.Name, Key: key, Models: models}); err != nil {
		return "", err
	}
	return providerAddr(p.Name, providerTabKey), nil
}

func (s *Server) providerLabel(p *engine.ProviderConf, raw string) error {
	label := strings.TrimSpace(raw)
	if utf8.RuneCountInString(label) > 80 || strings.IndexFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return fmt.Errorf("укажите название до 80 символов в одну строку")
	}
	if label != "" {
		for _, other := range s.eng.Providers() {
			if other.Name != p.Name && (strings.EqualFold(other.Name, label) || strings.EqualFold(other.Label, label)) {
				return fmt.Errorf("это название уже занято другим провайдером")
			}
		}
	}
	p.Label = label
	return nil
}

func (s *Server) setProviderLabel(id, raw string) error {
	p, ok := s.eng.Provider(id)
	if !ok || p.BaseURL == "" {
		return fmt.Errorf("провайдер не найден")
	}
	if err := s.providerLabel(&p, raw); err != nil {
		return err
	}
	// Keep the secret and every model bound to the existing provider ID.
	return s.eng.AddProvider(p)
}
