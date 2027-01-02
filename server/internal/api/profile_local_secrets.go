package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/auth"
)

const localSecretsHeader = "X-Sema-Local-Secrets"

func localSecretsScreen(screen string) bool {
	screen, _ = splitHighlight(screen)
	if len(screen) > 3072 || strings.ContainsAny(screen, "\x00\r\n") {
		return false
	}
	switch baseScreen(screen) {
	case "vault", secretsScreen:
		return true
	}
	base, project, _ := strings.Cut(screen, "@")
	_, _, record := splitProjectSecretAddress(base)
	return project != "" && (base == projectSecretsScreen || base == projectSecretsScreen+":choose" || base == projectSecretCreateScreen || record)
}

func localSecretsAction(body []byte) bool {
	req, ok := profileAction(body)
	if !ok || !localSecretsScreen(req.Screen) {
		return false
	}
	switch baseScreen(req.Screen) {
	case "vault":
		_, id, kind := splitEntity(req.Screen)
		switch req.Action {
		case "vault_add":
			return id == "new" && kind != "" && kind == req.Target
		case "vault_delete":
			return id != "" && id != "new" && id == req.Target
		}
	case secretsScreen:
		switch req.Action {
		case "add_secret", "dismiss_key", "save_secret_value", "replace_secret", "delete_secret",
			"grant_secret", "revoke_secret":
			return true
		case "rotate_key":
			return req.Screen == entityAddr(secretsScreen, "", secretsTabCrypt)
		}
	default:
		base, project, _ := strings.Cut(req.Screen, "@")
		mode, id, record := splitProjectSecretAddress(base)
		return (record && mode == "edit" && id == req.Target && req.Action == projectSecretUpdateAction) ||
			(base == projectSecretCreateScreen && req.Action == projectSecretCreateAction && project == req.Target) ||
			(base == projectSecretsScreen+":choose" && req.Action == "knowledge_project_secret_link") ||
			(base == projectSecretsScreen && req.Action == "knowledge_project_secret_unlink")
	}
	return false
}

func localSecretsRoute(r *http.Request) bool {
	u := r.URL
	if u == nil || u.Host != "" || u.Scheme != "" || u.User != nil || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	switch {
	case r.Method == http.MethodGet && u.Path == "/api/ui":
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return false
		}
		for key, values := range query {
			if len(values) != 1 || !profileQueryKey(u.Path, key) {
				return false
			}
		}
		return localSecretsScreen(query.Get("screen"))
	case r.Method == http.MethodPost && (u.Path == "/api/action" || u.Path == "/api/desk/vault/field"):
		return u.RawQuery == "" && !u.ForceQuery
	}
	return false
}

func exactHeader(r *http.Request, header, expected string) bool {
	values := r.Header.Values(header)
	return len(values) == 1 && values[0] == expected
}

// An explicit native Desk request can reach its own vault without changing
// profiles. The header never grants identity and is never sent to the peer.
func (s *Server) routeLocalSecrets(w http.ResponseWriter, r *http.Request, next http.Handler) {
	w.Header().Set("Cache-Control", "no-store")
	if !exactHeader(r, localSecretsHeader, "1") || !exactHeader(r, profilePeerHeader, "local") ||
		!exactHeader(r, "X-Sema-Layout", "desk") || auth.ProfilePeer(r) != "" ||
		!s.eng.Store().IsSourceDesk() || !auth.IsLoopback(r) || s.auth.Identify(r).Kind != "desk" ||
		r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" ||
		r.Header.Get("X-Forwarded-Proto") != "" || crossSite(r) || !localSecretsRoute(r) {
		http.Error(w, "Маршрут доступен только локальному хранилищу на Mac.", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost && s.eng.FullProfileReturnPending() {
		http.Error(w, "Завершите подтверждение возврата профиля перед изменением данных.", http.StatusConflict)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/action" {
		body, ok := profileReadBody(w, r)
		if !ok {
			return
		}
		if !localSecretsAction(body) {
			http.Error(w, "Действие недоступно в локальном хранилище на Mac.", http.StatusForbidden)
			return
		}
	}
	w.Header().Set(profilePeerHeader, "local")
	next.ServeHTTP(w, r)
}
