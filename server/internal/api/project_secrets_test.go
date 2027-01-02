package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProjectSecretsDesk(t *testing.T) {
	fx := secretsAgentsFix(t)
	s, st := fx.S, fx.St
	for _, id := range []string{"p-private", "p-other"} {
		if err := st.CreatePersonalProject(id, id); err != nil {
			t.Fatal(err)
		}
	}
	const value = "synthetic-project-secret-value"
	login, err := st.AddPersonalItem(store.PersonalItem{Kind: "login", Title: "Vault login", Fields: map[string]string{"password": value}})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"card", "identity", "note", "folder"} {
		if _, err := st.AddPersonalItem(store.PersonalItem{Kind: kind, Title: "Vault " + kind}); err != nil {
			t.Fatal(err)
		}
	}
	const name = "project-test-password"
	if err := st.SaveSecret(&store.Secret{Name: name, Kind: store.SecretPassword, Note: "private-vault-note"}, value); err != nil {
		t.Fatal(err)
	}
	const project = "p-private"
	list := projectSecretsScreen + "@" + project
	choose := projectSecretsScreen + ":choose@" + project
	summary := hub + "summary@" + project
	document := func(screen string, opts ...screenOpt) string {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", "", 0, false, false, opts...)
		if err != nil {
			t.Fatal(screen, err)
		}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		out := string(raw)
		for _, hidden := range []string{value, "private-vault-note"} {
			if strings.Contains(out, hidden) || d.Storable {
				t.Fatalf("private project document can leak content: %s", screen)
			}
		}
		return out
	}
	if !strings.Contains(document(summary, deskLayout), list) {
		t.Fatal("no entry from the project")
	}
	delegated := func(o *screenOptions) { o.delegated = true }
	if strings.Contains(document(summary, deskLayout, delegated), list) {
		t.Fatal("link in remote profile")
	}
	data := document(choose, deskLayout)
	for _, title := range []string{"Vault login", "Vault card", "Vault identity", "Vault note", "Vault folder", name} {
		if !strings.Contains(data, title) {
			t.Fatal("missing choice", title)
		}
	}
	for _, screen := range []string{list, choose, projectSecretsScreen + "@no-such-project"} {
		if _, err := s.buildScreenForPhone(screen, "", "", 0, false, false); err == nil {
			t.Fatalf("accepted outside Desk: %s", screen)
		}
		if _, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout, delegated); err == nil {
			t.Fatalf("accepted delegated document: %s", screen)
		}
		u := &url.URL{Path: "/api/ui", RawQuery: url.Values{"screen": {screen}}.Encode()}
		if profileAllowed(http.MethodGet, u, nil) {
			t.Fatalf("accepted remote profile request: %s", screen)
		}
		r := httptest.NewRequest(http.MethodGet, u.String(), nil)
		w := httptest.NewRecorder()
		if s.allowScreen(w, r, screen) || w.Code != http.StatusForbidden {
			t.Fatalf("accepted non-Desk HTTP request: %s", screen)
		}
	}

	token := "sema_d_" + strings.Repeat("x2", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	deskRequest := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:8000"
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Sema-Layout", "desk")
		return r
	}
	u := &url.URL{Path: "/api/ui", RawQuery: url.Values{"screen": {choose}}.Encode()}
	for _, mode := range []string{"live", "prefetch", "snapshot"} {
		r := deskRequest(http.MethodGet, u.String(), "")
		want := http.StatusNoContent
		switch mode {
		case "prefetch":
			r.Header.Set("X-Sema-Prefetch", "1")
		case "snapshot":
			r.URL.RawQuery += "&snapshot=1"
		default:
			want = http.StatusOK
		}
		w := httptest.NewRecorder()
		s.handleProfileUI(w, r, false)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Desk %s request: %d %v", mode, w.Code, w.Header())
		}
		body := w.Body.String()
		if strings.Contains(body, value) || strings.Contains(body, "Vault login") != (mode == "live") {
			t.Fatalf("unexpected metadata in %s request", mode)
		}
	}

	req := actionRequest{Screen: choose, Action: "knowledge_project_secret_link", Target: login, owner: true}
	if _, err := s.execute(req); !errors.Is(err, store.ErrWorkAccess) {
		t.Fatalf("owner outside Desk: %v", err)
	}
	req.desk = true
	for _, id := range []string{login, login, name} {
		req.Target = id
		if next, err := s.execute(req); err != nil || next != list {
			t.Fatalf("link %q: %q, %v", id, next, err)
		}
	}
	for _, bad := range []actionRequest{
		{Screen: choose, Target: "missing"},
		{Screen: projectSecretsScreen + ":choose@missing", Target: login},
		{Screen: list, Target: login},
	} {
		bad.desk, bad.owner, bad.Action = true, true, req.Action
		if _, err := s.execute(bad); !errors.Is(err, store.ErrWorkAccess) {
			t.Fatalf("accepted invalid link: %+v, %v", bad, err)
		}
	}
	out := document(list, deskLayout)
	if strings.Count(out, projectSecretRecordAddress(project, login, "view")) != 1 || !strings.Contains(out, entityAddr(secretsScreen, name, "")) {
		t.Fatal("linked records do not lead to their scoped screens")
	}
	if strings.Contains(document(projectSecretsScreen+"@p-other", deskLayout), login) {
		t.Fatal("another project contains the link")
	}
	if strings.Contains(document(choose, deskLayout), "Vault login") {
		t.Fatal("linked item still offered")
	}
	req.Screen, req.Action, req.Target = list, "knowledge_project_secret_unlink", name
	if _, err := s.execute(req); err != nil {
		t.Fatal(err)
	}
	if _, exists := st.Secret(name); !exists {
		t.Fatal("unlink removed the original")
	}
	if err := st.DeletePersonalItem(login); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(document(list, deskLayout), login) {
		t.Fatal("link remained after deletion")
	}
}
