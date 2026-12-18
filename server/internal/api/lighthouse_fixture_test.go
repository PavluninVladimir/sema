package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Один набор записей для контрольного теста и всех профилей Lighthouse.
func lighthouseServer(t *testing.T) *Server {
	t.Helper()
	s, st := testServer(t)
	start := time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC)
	message := &store.Message{
		MessageID: "<audit@example.test>", Subject: "Время переезда",
		FromAddr: "anna@example.test", FromName: "Анна", Account: "проба",
		Date: start.Add(-time.Hour), Status: store.StatusInboxOK,
	}
	if err := st.InsertMessage(message); err != nil {
		t.Fatal(err)
	}
	if message.ID != 1 {
		t.Fatalf("ожидали msg:1, получено msg:%d", message.ID)
	}
	const body = "Позвоните, чтобы уточнить время переезда."
	if err := st.SaveBody(message.ID, store.Body{Text: body, HTML: "<p>" + body + "</p>"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCalendarEvent(calendar.Event{
		ID: "audit", Calendar: "local", Zone: "UTC", Title: "Звонок по переезду",
		Start: start, End: start.Add(15 * time.Minute), SourceMessage: message.ID,
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLighthouseScreens(t *testing.T) {
	s := lighthouseServer(t)
	for screen, marker := range map[string]string{
		"msg:1":                    "Время переезда",
		"mail-client:reply~1":      "anna@example.test",
		"calendar:week~2026-12-17": "Звонок по переезду",
		"calendar:event~audit":     "Звонок по переезду",
		"calendar:new~2026-12-17":  `name="start_date" value="2026-12-17"`,
	} {
		t.Run(screen, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18766/ui?screen="+url.QueryEscape(screen), nil)
			req.RemoteAddr = "127.0.0.1:12345"
			res := httptest.NewRecorder()
			s.Handler().ServeHTTP(res, req)
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `data-screen="`+screen+`"`) || !strings.Contains(res.Body.String(), marker) {
				t.Errorf("HTTP %d, нет %q в %s", res.Code, marker, res.Body.String()[:min(180, res.Body.Len())])
			}
		})
	}
}

func TestLighthouseMessageIsLocal(t *testing.T) {
	s := lighthouseServer(t)
	bodies, err := s.eng.Store().Bodies([]int64{1})
	if err != nil {
		t.Fatal(err)
	}
	// ThreadView при отсутствии HTML пытается получить его через IMAP.
	if bodies[1].HTML == "" {
		t.Fatal("Для открытия письма потребуется IMAP")
	}
}
