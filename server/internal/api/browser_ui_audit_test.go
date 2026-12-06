package api

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// TestBrowserUIAuditStand starts a fresh, loopback-only server for Playwright.
func TestBrowserUIAuditStand(t *testing.T) {
	addr := os.Getenv("SEMA_UI_AUDIT_STAND")
	if addr == "" {
		t.Skip("нужен SEMA_UI_AUDIT_STAND=127.0.0.1:18766")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("стенд доступен только на loopback")
	}
	var s *Server
	if os.Getenv("SEMA_UI_AUDIT_FIXTURE") == "populated" {
		s, _ = phoneFixtures(t)
	} else {
		s, _ = testServer(t)
	}
	modelsFixAdd(t, s, engine.ModelConf{Name: "Резерв Qwen", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "qwen"})
	if err := s.eng.SetRoleField(engine.RoleFilter, "model", "тестовая"); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "ключ-на-тестовом-стенде"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.Store().HoldRef(engine.WorkSessionFold, "1", "Тестовая ошибка свёртки"); err != nil {
		t.Fatal(err)
	}
	modelsFixAdd(t, s, engine.ModelConf{Name: "OpenRouter fixture", Type: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "fixture"})
	if err := s.eng.SetProviderKey("OpenRouter", "ключ-для-тестового-openrouter"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.Notify(&store.Notification{Key: "price:OpenRouter", Title: "Цены · OpenRouter: новых 1", Level: "info"}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.InstallModule(&engine.Module{Name: serverSettingsModule, Title: "Серверы под присмотром", Instructions: "Серверный модуль"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.Notify(&store.Notification{
		Key: "role:Арбитр", Title: "Роль «Арбитр»: модель не отвечает", Level: "warn",
		Actions: []store.NotifyAction{{Kind: "goto", Label: "Открыть модели", Screen: modelsScreen}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.Store().AddSlowRequests([]store.SlowRequest{{
		At: time.Now(), Section: "inbox", Method: http.MethodGet, Source: "server",
		TotalMS: 4797, BuildMS: 4766, RenderMS: 27, SQLMS: 1,
	}}); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	fmt.Printf("Стенд готов на http://%s\n", listener.Addr())
	err = server.Serve(listener)
	if err != http.ErrServerClosed {
		t.Fatal(err)
	}
}
