package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/host"
)

// deskOn — Сёма запущен приложением: пропуск действует до конца теста.
func deskOn(t *testing.T) string {
	t.Helper()
	token := "sema_d_" + strings.Repeat("d7", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		t.Setenv(auth.DeskTokenEnv, "")
		_, _ = auth.TakeDeskToken()
	})
	return token
}

// Через файл-сокет Сёма на Mac ходит по своему пропуску, как по петле, а без
// пропуска сокет не пускает и при выключенном местном входе.
func TestDeskThroughSocket(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	token := deskOn(t)
	dir, err := os.MkdirTemp("", "sema") // t.TempDir бывает длиннее предела пути сокета
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "sema.sock")
	ln, err := host.Listen(host.SocketPrefix + path)
	if err != nil {
		t.Fatal(err)
	}
	srv := plainServer("", s.Handler())
	srv.ConnContext = connContext
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	get := func(bearer string) int {
		req, _ := http.NewRequest("GET", "http://localhost/api/ui?screen=inbox", nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(token); code != http.StatusOK {
		t.Fatalf("экран через сокет по пропуску: %d", code)
	}
	if code := get(""); code != http.StatusUnauthorized {
		t.Fatalf("сокет без пропуска пустил при выключенном местном входе: %d", code)
	}
}

// Временная дверь: ссылку просит только приложение, билет одноразовый,
// cookie двери пускает только туда, ради чего дверь открыли, и только
// чтением; страница «готово» — без пропуска, всё прочее — отказ.
func TestDeskDoor(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	token := deskOn(t)
	t.Cleanup(s.door.close)

	if w := doRequest(s, "POST", deskDoorPath, `{"path":"/api/ui?screen=inbox"}`, "127.0.0.1:5000", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("дверь открылась без пропуска: %d", w.Code)
	}
	w := doRequest(s, "POST", deskDoorPath, `{"path":"/api/ui?screen=inbox"}`, "127.0.0.1:5000", token)
	if w.Code != http.StatusOK {
		t.Fatalf("ссылка для браузера: %d %s", w.Code, w.Body.String())
	}
	var got struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(got.URL)
	if err != nil || link.Hostname() != "127.0.0.1" || !strings.HasPrefix(link.Path, doorEnter) {
		t.Fatalf("ссылка %q", got.URL)
	}
	origin := link.Scheme + "://" + link.Host

	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(method, raw string, cookie *http.Cookie) (*http.Response, string) {
		req, _ := http.NewRequest(method, raw, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	resp, _ := call("GET", got.URL, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/api/ui?screen=inbox" {
		t.Fatalf("билет: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var key *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == doorCookie {
			key = c
		}
	}
	if key == nil || !key.HttpOnly {
		t.Fatal("cookie двери не выдана или видна скриптам")
	}
	if resp, _ := call("GET", got.URL, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("билет сработал второй раз: %d", resp.StatusCode)
	}
	if resp, body := call("GET", origin+"/api/ui?screen=inbox", key); resp.StatusCode != http.StatusOK {
		t.Fatalf("путь по cookie двери: %d %.200s", resp.StatusCode, body)
	}
	if resp, _ := call("GET", origin+"/api/ui?screen=inbox", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("без cookie дверь пустила: %d", resp.StatusCode)
	}
	if resp, _ := call("GET", origin+"/api/files/1", key); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cookie двери пустила на чужой путь: %d", resp.StatusCode)
	}
	if resp, _ := call("POST", origin+"/api/action", key); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("действие через дверь: %d", resp.StatusCode)
	}
	if resp, body := call("GET", origin+"/", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Готово") {
		t.Fatalf("страница «готово»: %d", resp.StatusCode)
	}
	if resp, _ := call("GET", origin+"/mcp/oauth/callback?state=чужой&code=x", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("возврат MCP с чужим state пущен: %d", resp.StatusCode)
	}

	for _, bad := range []string{"//evil.example/x", "http://evil.example/x", `/\evil`, "/door/abc", "/", deskDoorPath, "api/ui",
		"/api/desk/transfer/v1/source", "/api/desk/%74ransfer/v1/source", "/api/desk/x/../transfer/v1/source"} {
		if _, err := s.doorLink(bad); err == nil {
			t.Errorf("дверь согласилась вести на %q", bad)
		}
	}
	s.door.close()
	if _, err := net.Dial("tcp", link.Host); err == nil {
		t.Error("закрытая дверь всё ещё слушает порт")
	}
}

// Вход на сервер MCP из Сёма на Mac: адрес возврата — временная дверь, и
// возврат с live state, начатым приложением, дверь пропускает без cookie.
func TestDeskMCPLoginReturnsThroughDoor(t *testing.T) {
	s, _, _, _ := mcpSetup(t)
	deskOn(t)
	t.Cleanup(s.door.close)
	if _, err := s.integrationsActions(actionRequest{Action: "mcp_login", Target: "sing",
		origin: "http://localhost", who: "desk", desk: true}); err != nil {
		t.Fatal(err)
	}
	link, state := pendingLink(t, s)
	back := mustParse(t, link).Query().Get("redirect_uri")
	origin, err := s.doorOrigin()
	if err != nil {
		t.Fatal(err)
	}
	if back != origin+"/mcp/oauth/callback" {
		t.Fatalf("адрес возврата %q, а дверь %q", back, origin)
	}
	if who := s.eng.MCPLoginWho(state); who != "desk" {
		t.Fatalf("вход начат от имени %q", who)
	}
	resp, err := http.Get(back + "?state=" + url.QueryEscape(state) + "&error=access_denied")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		t.Fatal("дверь не пустила возврат с входа, начатого приложением")
	}
}
