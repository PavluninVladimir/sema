package api

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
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
	switch os.Getenv("SEMA_UI_AUDIT_FIXTURE") {
	case "lighthouse":
		s = lighthouseServer(t)
	case "capture":
		s, _ = phoneFixtures(t)
		seedCapture(t, s)
		seedCaptureDeskHealth(s)
	case "populated":
		s, _ = phoneFixtures(t)
	default:
		s, _ = testServer(t)
	}
	modelsFixAdd(t, s, engine.ModelConf{Name: "Резерв Qwen", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "qwen"})
	local := "тестовая"
	router := engine.ModelConf{Name: "OpenRouter fixture", Type: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "fixture"}
	if isCaptureStand(t) {
		local = "Qwen 3"
		router.Name, router.Model = "OpenRouter · Qwen 3", "Qwen 3"
	}
	if err := s.eng.SetRoleField(engine.RoleFilter, "model", local); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "ключ-на-тестовом-стенде"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.Store().HoldRef(engine.WorkSessionFold, "1", "Тестовая ошибка свёртки"); err != nil {
		t.Fatal(err)
	}
	modelsFixAdd(t, s, router)
	if err := s.eng.SetProviderKey("OpenRouter", "ключ-для-тестового-openrouter"); err != nil {
		t.Fatal(err)
	}
	// В снимках нужны карточки. Фоновая доставка на отсутствующий Mac
	// записывала notify.mac_last_err уже после подготовки журнала.
	notify := s.eng.Notify
	if isCaptureStand(t) {
		notify = s.eng.Store().PutNotification
	}
	if _, err := notify(&store.Notification{Source: "core", Key: "price:OpenRouter", Title: "Цены · OpenRouter: новых 1", Level: "info"}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.InstallModule(&engine.Module{Name: serverSettingsModule, Title: "Серверы под присмотром", Instructions: "Серверный модуль"}); err != nil {
		t.Fatal(err)
	}
	if _, err := notify(&store.Notification{
		Source: "core", Key: "role:Арбитр", Title: "Роль «Арбитр»: модель не отвечает", Level: "warn",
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
	if isCaptureStand(t) {
		pinCaptureDates(t, s)
		// Эталон Firefox снят днём 18 декабря: письма 17-го подписаны «вчера
		// в 15:20», дата «было на» у остатка — 18-е, тихие часы канала
		// (23:00–8:00) не идут. На системных часах 19 декабря утром
		// разошлись десять кадров: «в четверг», «2026-12-19» и «тихие часы»
		// вместо «не дошло».
		s.screenNow = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	}
	// Прогрев до HoldRef мог сохранить состояние очереди без ошибки.
	s.eng.ResetHealth()
	if os.Getenv("SEMA_GEOMETRY") == "1" && isCaptureStand(t) {
		for i, subject := range []string{"Переезд: дата и список мебели", "Проверка сметы"} {
			if err := s.eng.Store().InsertMessage(&store.Message{
				MessageID: fmt.Sprintf("<inbox%d@example.org>", i), Account: "owner@example.org",
				FromName: "Анна Ковалёва", FromAddr: "anna@example.org", Subject: subject,
				Snippet: "Грузчики могут в пятницу или в субботу утром.", Status: store.StatusInboxOK, Date: time.Now().Add(-time.Duration(i) * time.Minute),
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if os.Getenv("SEMA_EXECUTOR_FIXTURE") == "1" && isCaptureStand(t) {
		for _, client := range []string{"Pi", "Claude Code", "Qwen Code", "Codex"} {
			_, err := s.eng.Store().Executor(t.Context(), store.ExecutorScope{Station: "fixture", Project: "demo", Client: client}, store.ExecutorRequest{Operation: "create", Request: "demo", Goal: "Проверить поиск на телефоне", Checks: []string{"Найти письмо", "Измерить ширину поиска"}})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// Пропуск существует только в изолированном тесте. В журнал и через
	// HTTP он не попадает, тестовый клиент читает файл из временной папки.
	if account := os.Getenv("SEMA_UI_AUDIT_MEMBER"); account != "" {
		st := s.eng.Store()
		var secret string
		sdCheck(t, st.InitWorkspaceOwner(func(v string) error { secret = v; return nil }))
		owner, ok := st.TokenByValue(secret)
		if !ok {
			t.Fatal("не выдан пропуск стенда")
		}
		m, err := st.WorkspaceSelf(owner)
		sdCheck(t, err)
		until := time.Now().UTC().Add(20 * time.Minute)
		key, err := st.GrantWorkspace(owner, m.Workspace, store.WorkspaceGrant{Account: account, Role: "member", Expires: &until})
		sdCheck(t, err)
		if os.Getenv("SEMA_UI_AUDIT_PROFILES") == "1" {
			sdCheck(t, s.eng.PublishWorkspaceModels(owner, m.Workspace, account, []engine.WorkspaceModelOffer{
				{Profile: "Разработка", Label: "Помощник проекта", Model: "Резерв Qwen"},
				{Profile: "Обзор", Label: "Редактор", Model: router.Name},
			}))
		}
		path, err := os.CreateTemp("", "sema-audit-member-*")
		sdCheck(t, err)
		defer os.Remove(path.Name())
		_, err = path.WriteString(key)
		sdCheck(t, err)
		sdCheck(t, path.Close())
	}
	handler := s.Handler()
	if os.Getenv("SEMA_UI_AUDIT_FIXTURE") == "capture" {
		empty, db := emptyServer(t)
		if err := db.SetSetting(auth.SettingLocalOpen, "true"); err != nil {
			t.Fatal(err)
		}
		firstRun, configured := empty.Handler(), handler
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Sema-Test-First-Run") == "1" {
				firstRun.ServeHTTP(w, r)
				return
			}
			configured.ServeHTTP(w, r)
		})
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	fmt.Printf("Стенд готов на http://%s\n", listener.Addr())
	err = server.Serve(listener)
	if err != http.ErrServerClosed {
		t.Fatal(err)
	}
}
