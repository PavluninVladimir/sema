package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestModelControlScreenActions(t *testing.T) {
	peer := store.ModelPeer{ID: "peer-id", Name: "Другой узел", Online: true}
	for _, tc := range []struct {
		name, mode, actionList string
		desk, keys, conflict   bool
	}{
		{name: "на сервере", mode: "local", actionList: "grant grant_keys"},
		{name: "в приложении на Mac", mode: "local", desk: true, actionList: "preview"},
		{name: "разрешение", mode: "grant", actionList: "cancel"},
		{name: "проверка без ключей", mode: "preview", desk: true, actionList: "claim cancel"},
		{name: "проверка с ключами", mode: "preview", desk: true, keys: true, actionList: "claim claim_keys cancel"},
		{name: "ожидание передачи", mode: "pending", desk: true, keys: true, actionList: "retry"},
		{name: "управляет другой узел", mode: "remote", actionList: "sync return"},
		{name: "конфликт при возврате", mode: "remote", conflict: true, actionList: "sync release_conflict"},
		{name: "управляет этот узел", mode: "host"},
		{name: "ожидание возврата", mode: "returning", actionList: "retry"},
		{name: "ошибка состояния", mode: "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := engine.ModelControlInfo{
				Mode: tc.mode, Peer: peer.ID, Peers: []store.ModelPeer{peer},
				Keys: tc.keys, Conflict: tc.conflict, Preview: []string{"Модель для перевода"}, Notice: "Текущее состояние",
			}
			section := modelControlSection(info, tc.desk, tc.desk)
			status := section.Children[0]
			if status.Subtitle == "" || status.Caption != info.Notice {
				t.Fatalf("строка состояния: %+v", status)
			}
			var actions []string
			for _, row := range section.Children {
				for _, a := range row.Actions {
					op, ok := strings.CutPrefix(a.Action, modelControlActionPrefix)
					if !ok || a.Target != peer.ID || a.Deferrable {
						t.Fatalf("действие: %+v", a)
					}
					if (op == "preview" || op == "claim" || op == "claim_keys" || op == "grant_keys" || op == "return" || op == "release_conflict") && a.Confirm == "" {
						t.Fatalf("нет подтверждения: %+v", a)
					}
					actions = append(actions, op)
				}
			}
			if got := strings.Join(actions, " "); got != tc.actionList {
				t.Fatalf("действия %q, ожидались %q", got, tc.actionList)
			}
			if tc.mode == "preview" && section.Children[1].Subtitle != info.Preview[0] {
				t.Fatalf("нет состава переноса: %+v", section)
			}
		})
	}
	desktopBrowser := modelControlSection(engine.ModelControlInfo{Mode: "local", Peers: []store.ModelPeer{peer}}, false, true)
	if len(desktopBrowser.Children[1].Actions) != 0 {
		t.Fatalf("в браузере на компьютере показываются действия сервера: %+v", desktopBrowser)
	}
	peer.Online = false
	offline := modelControlSection(engine.ModelControlInfo{Mode: "local", Peers: []store.ModelPeer{peer}}, true, true)
	if len(offline.Children[1].Actions) != 0 {
		t.Fatalf("у отключённого узла есть действия: %+v", offline)
	}
}

func TestModelControlOwnerOnlineOnly(t *testing.T) {
	s, st := testServer(t)
	token, err := st.AddToken("Токен со всеми правами", []string{"all"})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	request := func(method, path, body, bearer string, prefetch bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1:8765"
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Sema-Layout", "desk")
		}
		if prefetch {
			r.Header.Set("X-Sema-Prefetch", "1")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, base := range []string{"/api/ui", "/ui"} {
		screen := base + "?screen=" + url.QueryEscape(modelControlScreen)
		if w := request(http.MethodGet, screen, "", "", false); w.Code != 200 ||
			w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), "Нет подключённых компьютеров") {
			t.Fatalf("экран владельца %s: %d / %s", base, w.Code, w.Header().Get("Cache-Control"))
		}
		for _, mode := range []struct {
			query    string
			bearer   string
			prefetch bool
			status   int
		}{
			{bearer: token, status: 403},
			{query: "&snapshot=1", status: 204},
			{prefetch: true, status: 204},
		} {
			w := request(http.MethodGet, screen+mode.query, "", mode.bearer, mode.prefetch)
			if w.Code != mode.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("защита экрана %s: %d / %s, ожидалось %d", base, w.Code, w.Header().Get("Cache-Control"), mode.status)
			}
		}
	}
	roles := "/api/ui?screen=" + url.QueryEscape(modelsScreen)
	looksLive := func(w *httptest.ResponseRecorder) bool {
		return strings.Contains(w.Body.String(), "Модели вызывает сервер Сёмы")
	}
	if w := request(http.MethodGet, roles, "", "", false); w.Code != 200 || !looksLive(w) {
		t.Fatalf("нет статуса на вкладке ролей: %d", w.Code)
	}
	for _, addr := range []string{modelsScreen, modelsScreen + "~" + modelsTabIssues} {
		screen := "/api/ui?screen=" + url.QueryEscape(addr)
		if w := request(http.MethodGet, screen, "", "", false); w.Code != 200 ||
			!strings.Contains(w.Body.String(), `"storable":true`) || !strings.Contains(w.Body.String(), `"snapshotDiffers":true`) ||
			!strings.Contains(w.Body.String(), modelControlScreen) {
			t.Fatalf("живой экран %s без указания на отдельный снимок: %d", addr, w.Code)
		}
		if w := request(http.MethodGet, screen+"&snapshot=1", "", "", false); w.Code != 200 || looksLive(w) ||
			!strings.Contains(w.Body.String(), `"storable":true`) || strings.Contains(w.Body.String(), modelControlScreen) ||
			strings.Contains(w.Body.String(), `"snapshotDiffers":true`) {
			t.Fatalf("снимок экрана %s: %d", addr, w.Code)
		}
	}
	if w := request(http.MethodGet, roles, "", token, false); w.Code != 200 || looksLive(w) {
		t.Fatalf("вкладка ролей для токена: %d", w.Code)
	}
	action := `{"action":"model_control_preview","target":"peer-id","screen":"settings:models~control","owner":true,"desk":true}`
	for _, tc := range []struct {
		url, token string
		prefetch   bool
	}{
		{url: "/api/action", token: token},
		{url: "/api/action"},
		{url: "/api/action?snapshot=1"},
		{url: "/api/action", prefetch: true},
	} {
		w := request(http.MethodPost, tc.url, action, tc.token, tc.prefetch)
		if w.Code != 403 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("действие без права: %d / %s", w.Code, w.Header().Get("Cache-Control"))
		}
	}
}
