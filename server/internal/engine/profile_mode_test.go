package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProtectedProfileModels(t *testing.T) {
	t.Setenv("SEMA_HOST_ALIAS", "")
	e, st := newTestEngine(t, "", nil)
	var unavailable atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprint(w, `{"choices":[{"message":{"content":"готово"}}]}`)
		case "/v1/embeddings":
			fmt.Fprint(w, `{"data":[{"index":0,"embedding":[1,2]}]}`)
		default:
			t.Errorf("неизвестный путь: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	for _, m := range []ModelConf{
		{Name: "локальная", Type: "openai", BaseURL: srv.URL + "/v1", Model: "local", Trusted: true},
		{Name: "мост", Type: "openai", BaseURL: srv.URL + "/v1", Model: "codex", Trusted: true},
	} {
		if err := e.AddModel(m); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SEMA_HOST_ALIAS", "192.0.2.42")
	for _, m := range []ModelConf{
		{Name: "сетевая", Type: "openai", BaseURL: "http://192.168.10.2:1234/v1", Model: "lan", Trusted: true},
		{Name: "подписка", Type: "cli", BaseURL: "codex", Model: "codex"},
		{Name: "подмена", Type: "openai", BaseURL: "http://localhost:1234/v1", Model: "alias", Trusted: true},
	} {
		if err := e.AddModel(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.SetRoleField(RoleChat, "model", "локальная"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRoleField(RoleChat, "spare", "сетевая"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{store.ProfileLocal, store.ProfileHybrid} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			unavailable.Store(false)
			if err := st.SetProfileMode(mode); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"сетевая", "подписка", "подмена", "мост"} {
				if _, err := e.provider(name).Complete(ctx, "искусственный текст"); !errors.Is(err, llm.ErrLocalModelsOnly) {
					t.Errorf("модель %s: %v", name, err)
				}
			}
			if out, _, err := e.AskRole(ctx, RoleChat, "искусственный текст"); out != "готово" || err != nil {
				t.Fatalf("локальная модель: %q, %v", out, err)
			}
			unavailable.Store(true)
			if _, by, err := e.AskRole(ctx, RoleChat, "искусственный текст"); by != "сетевая" || !errors.Is(err, llm.ErrLocalModelsOnly) {
				t.Fatalf("сетевая запасная получила запрос: %s, %v", by, err)
			}
			unavailable.Store(false)
			if _, err := e.SetEmbeddings("test-embed", "http://localhost:1234/v1"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.embedIfAllowed(ctx, "выдуманный документ"); !errors.Is(err, llm.ErrLocalModelsOnly) {
				t.Fatalf("эмбеддер с подстановкой: %v", err)
			}
			t.Setenv("SEMA_HOST_ALIAS", "")
			if _, err := e.SetEmbeddings("test-embed", srv.URL+"/v1"); err != nil {
				t.Fatal(err)
			}
			if vec, err := e.embedIfAllowed(ctx, "выдуманный документ"); len(vec) != 2 || err != nil {
				t.Fatalf("локальный эмбеддер: %v, %v", vec, err)
			}
		})
	}
}

func TestProtectedProfileAgentData(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	removeQuietHours(t, st)
	if err := st.SaveAgent(&store.Agent{Name: "тестовая станция", State: store.AgentOK,
		Can: []string{CanNotify}, Allowed: []string{CanNotify}}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{store.ProfileLocal, store.ProfileHybrid} {
		if err := st.SetProfileMode(mode); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{CanMemory + ".development.v1", CanMemory + ".memory_recall", CanExecutor + ".managed.v1", CanNotify + ".лента"} {
			res, err := e.handleAgentAsk(t.Context(), "тестовая станция", method, json.RawMessage(`{}`))
			if res != nil || !errors.Is(err, errAgentProfileData) {
				t.Errorf("%s/%s: %v, %v", mode, method, res, err)
			}
		}
		id, err := e.Notify(&store.Notification{Key: "test:" + mode, Level: "warn", Title: "Ивановы", Summary: "искусственное содержание"})
		if err != nil {
			t.Fatal(err)
		}
		n, ok := st.Notification(id)
		if !ok || !n.Undelivered() || len(e.NotifyFeedFor(0, 10)) != 0 {
			t.Fatalf("уведомление не осталось на устройстве: %+v", n)
		}
		if _, err := e.handleAgentAsk(t.Context(), "тестовая станция", notifyCountMethod, nil); err != nil {
			t.Errorf("разрешённый счётчик: %v", err)
		}
	}
	if err := st.SetProfileMode(store.ProfileNormal); err != nil {
		t.Fatal(err)
	}
	if cards := e.NotifyFeedFor(0, 10); len(cards) != 2 {
		t.Fatalf("обычный режим не вернул ленту: %+v", cards)
	}
}
