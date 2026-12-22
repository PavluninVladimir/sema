package api

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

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
	if !known {
		if err = s.eng.AddProvider(p); err != nil {
			return "", err
		}
	}
	if err = s.connectAll(catalogState{Provider: p.Name, Key: key, Models: models}); err != nil {
		return "", err
	}
	return providerAddr(p.Name, providerTabKey), nil
}
