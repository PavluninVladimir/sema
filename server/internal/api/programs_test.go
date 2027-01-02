package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
)

func TestRemoteSettingsOrigin(t *testing.T) {
	for _, bad := range []string{"http://localhost:8765", "http://127.0.0.1:8000", "https://[::1]", "file:///tmp/test", "https://name:pw@server.local", "https://host/callback", "https://host/?key=123", "https://host/#bad", "http://example.org"} {
		if settingsLink(bad) != "" {
			t.Fatal(bad)
		}
	}
	if got := settingsLink("https://sema.local:8443"); got != "https://sema.local:8443/#screen=settings" {
		t.Fatal(got)
	}
}
func TestRemoteSettingsBrowserOnly(t *testing.T) {
	desk, local := testServer(t)
	host, st := testServer(t)
	local.SetSourceDesk(true)
	const token = "test-desk-programs-token-for-settings-only"
	t.Setenv(auth.DeskTokenEnv, token)
	_, err := auth.TakeDeskToken()
	profileCheck(t, err)
	t.Cleanup(func() { _, _ = auth.TakeDeskToken() })
	profileCheck(t, st.SetSetting("auth.origin", "https://sema.local:8443"))
	_ = host.Handler()
	handler := desk.Handler()
	mac, peer := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(mac.ID, true))
	profileCheck(t, desk.eng.SelectProfile(t.Context(), peer.ID))
	r := httptest.NewRequest(http.MethodGet, "/api/ui?screen=settings", nil)
	r.Host = "localhost"
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Sema-Layout", "desk")
	r.Header.Set(profilePeerHeader, peer.ID)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var doc Document
	profileCheck(t, json.Unmarshal(w.Body.Bytes(), &doc))
	if len(doc.Components) != 2 || len(doc.Components[0].Children) != 1 {
		t.Fatalf("unexpected settings %d %q", w.Code, doc.Heading)
	}
	row := doc.Components[0].Children[0]
	if len(row.Actions) != 1 || row.Actions[0].Target != "https://sema.local:8443/#screen=settings" || row.Actions[0].Action != "$open" || !strings.Contains(row.Subtitle, "на сервере") {
		t.Fatal(row.Subtitle, row.Meta)
	}
	if profileRemoteUI(programScreen) || profileDataActionRequest(actionRequest{Action: "program_install", Screen: programScreen, Target: "pi"}) {
		t.Fatal("remote write exposed")
	}
}
func TestProgramSelectionAndGuards(t *testing.T) {
	s, _ := testServer(t)
	for _, req := range []actionRequest{{Action: "program_install", Target: "pi", Screen: programScreen}, {Action: "program_login", Target: "codex", Screen: programScreen, owner: true, who: "profile:remote"}, {Action: "program_install", Target: "other", Screen: programScreen, owner: true}, {Action: "program_models", Target: "pi", Screen: "tasks", owner: true}} {
		req.ctx = context.Background()
		if s.programAction(req) == nil {
			t.Fatal(req.Action)
		}
	}
	ids := []string{"team/a", "local/x", "team/b/c"}
	ps, ms := providerOptions(ids, "team")
	if strings.Join(ps, ",") != "local,team" || strings.Join(ms, ",") != "a,b/c" {
		t.Fatal(ps, ms)
	}
	s.programs.ids = map[string][]string{"pi": ids}
	req := actionRequest{Action: "program_connect", Target: "pi/team", Params: map[string]string{"model": "bad"}, Screen: programScreen, owner: true, ctx: t.Context()}
	if s.programAction(req) == nil {
		t.Fatal("unknown model accepted")
	}
	req.Params["model"] = "b/c"
	req.Params["name"] = "test-group"
	if err := s.programAction(req); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.eng.ModelCards() {
		if m.Name == "test-group" && m.Model == "team/b/c" && m.BaseURL == "pi" {
			return
		}
	}
	t.Fatal("wrong model")
}
func TestProgramDeviceFlow(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n[ \"$1 $2\" = 'login --device-auth' ] || exit 1\necho 'ABCD-1234' >&2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var code string
	if err := loginProgram(t.Context(), "codex", func(value string) { code = value }); err != nil || code != "ABCD-1234" {
		t.Fatal(err)
	}
	s, _ := testServer(t)
	s.programs.code = code
	s.programs.who = "session:1"
	s.programs.running = "codex"
	doc := &Document{}
	s.showDeviceCode(doc, "session:2")
	if len(doc.Components) > 0 {
		t.Fatal("wrong session")
	}
	s.showDeviceCode(doc, "session:1")
	if len(doc.Components) != 1 {
		t.Fatal("missing code")
	}
}

func TestPiCatalogImport(t *testing.T) {
	home := t.TempDir()
	data := `{"providers":{"local":{"api":"openai-completions","baseUrl":"http://127.0.0.1:8000/v1","models":[{"id":"model","maxTokens":1024,"contextWindow":8192,"reasoning":false}]}}}`
	for _, bad := range []string{strings.Replace(data, "local", "!run", 1), strings.Replace(data, "/v1", "/v1?token=bad", 1), strings.Replace(data, `"api":`, `"apiKey":"private","api":`, 1), data + data} {
		if _, err := parsePiCatalog([]byte(bad)); err == nil {
			t.Error("accepted unsafe config")
		}
	}
	if err := importPiCatalog(home, []byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := importPiCatalog(home, []byte(data)); err == nil {
		t.Error("overwrote provider")
	}
	raw, err := os.ReadFile(filepath.Join(home, ".pi/agent/models.json"))
	var saved struct {
		Providers map[string]struct {
			APIKey string `json:"apiKey"`
			Models []piModel
		}
	}
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Providers["custom-local"].APIKey != "local" || len(saved.Providers["custom-local"].Models) != 1 {
		t.Fatal("не сохранён локальный провайдер")
	}
	if err := os.WriteFile(filepath.Join(home, ".pi/agent/auth.json"), []byte(`{"custom-other":{"type":"api_key"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := importPiCatalog(home, []byte(strings.Replace(data, "local", "other", 1))); err == nil {
		t.Fatal("использована существующая учётная запись")
	}
}

func TestProgramBrowserSettings(t *testing.T) {
	s, st := testServer(t)
	token, err := st.AddToken("Токен", []string{"all"})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tool := range []string{"pi", "codex"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s.programs.ids = map[string][]string{"pi": {"local/model-1", "local/model-2", "team/third"}}
	s.catalog = catalogState{Provider: "Pi"}
	for _, base := range []string{"/ui", "/api/ui"} {
		for _, screen := range []string{programScreen, connectClientScreen} {
			r := httptest.NewRequest("GET", base+"?screen="+screen, nil)
			r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1:8765"
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, "model-1") || !strings.Contains(body, "third") || !strings.Contains(body, "program_connect") || !strings.Contains(body, "program_login") {
				t.Errorf("%s %s: %d models=%v login=%v connect=%v", base, screen, w.Code, strings.Contains(body, "third"), strings.Contains(body, "program_login"), strings.Contains(body, "program_connect"))
			}
			if screen == programScreen {
				if w.Header().Get("Cache-Control") != "no-store" {
					t.Error("cacheable")
				}
				r.Header.Set("Authorization", "Bearer "+token)
				w = httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != 403 {
					t.Fatalf("token: %d", w.Code)
				}
			}
		}
	}
}

func TestProgramPiEndpoint(t *testing.T) {
	fields := map[string]string{"provider": "omlx", "address": "https://mac.local:8000/v1", "api": "openai-completions", "models": "model-a, model-b"}
	raw, err := newPiProvider(fields)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parsePiCatalog(raw)
	if err != nil || len(c.Providers["custom-omlx"].Models) != 2 {
		t.Fatal(err)
	}
	fields["address"] = "https://example.org/v1?key=private"
	if _, err := newPiProvider(fields); err == nil {
		t.Error("accepted credentials in URL")
	}
}

func TestProgramInstallUsesFixedPackage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+filepath.Join(dir, ".local", "bin"))
	t.Setenv("SEMA_KEY", "never-inherit")
	script := `#!/bin/sh
set -eu
test -z "${SEMA_KEY:-}"
test "$1" = install && test "$2" = --global && test "$3" = --prefix && test "$4" = "$HOME/.local" || exit 1
test "$5" = --ignore-scripts
test "${10}" = @earendil-works/pi-coding-agent@1.12.0
mkdir -p "$HOME/.local/bin"
printf '#!/bin/sh\ntest "$1" = --version\n' > "$HOME/.local/bin/pi"
chmod 700 "$HOME/.local/bin/pi"
`
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := installProgram(t.Context(), "pi;echo"); err == nil {
		t.Fatal("unrecognized package accepted")
	}
	if err := installProgram(t.Context(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := installProgram(t.Context(), "pi"); err == nil {
		t.Fatal("existing executable replaced")
	}
}
