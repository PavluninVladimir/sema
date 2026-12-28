package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func seedCaptureDeskHealth(s *Server) {
	// Параллельные запросы стенда не меняют набор измерений для сводки.
	// Те же вычисления статистики работают на любых показаниях.
	s.deskAPI.reportSamples = func(since time.Time) []deskTiming {
		return []deskTiming{
			{since, "/api/action", 4 * time.Millisecond},
			{since, "/api/action", 8 * time.Millisecond},
			{since, "/api/ui", 3 * time.Millisecond},
			{since, "/api/ui", 7 * time.Millisecond},
			{since, "/api/ui", 12 * time.Millisecond},
		}
	}
}

func TestCaptureDeskHealthAndConnection(t *testing.T) {
	s, st := testServer(t)
	// Временный IMAP использует пароль приложения и случайный порт.
	// Для рендеринга формы подключение к нему не требуется.
	const account = "проба"
	if err := st.SaveAccounts([]*store.Account{{Name: account, Email: "demo@example.org", Host: "127.0.0.1", Port: 34917}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMailConf(account, &store.MailConf{
		Host: "127.0.0.1", Port: 34917, Username: "demo@example.org", Folders: []string{"INBOX", "Notes"},
	}); err != nil {
		t.Fatal(err)
	}
	seedCaptureDeskHealth(s)
	render := func(screen, phone string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/ui?screen="+url.QueryEscape(screen), nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-Sema-Phone", phone)
		res := httptest.NewRecorder()
		s.handleWebUI(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s, телефон %s: HTTP %d", screen, phone, res.Code)
		}
		return res.Body.String()
	}

	s.deskAPI.record(deskTiming{time.Now(), "/api/test-capture", time.Second})
	for _, phone := range []string{"0", "1"} {
		body := render("health", phone)
		for _, marker := range []string{"Скорость API", "/api/action", "/api/ui", "6 мс", "7 мс", "12 мс"} {
			if !strings.Contains(body, marker) {
				t.Errorf("078, телефон %s: нет %q", phone, marker)
			}
		}
		if strings.Contains(body, "/api/test-capture") {
			t.Errorf("078, телефон %s: показан замер живого запроса", phone)
		}
		body = render("settings:mail@"+account+"~conn", phone)
		if !strings.Contains(body, "Пароль приложения") || !strings.Contains(body, `name="host"`) ||
			strings.Contains(body, `name="port"`) || strings.Contains(body, `value="34917"`) || strings.Contains(body, "127.0.0.1:34917") {
			t.Errorf("091, телефон %s: форма подключения показывает порт временного IMAP", phone)
		}
	}
}
