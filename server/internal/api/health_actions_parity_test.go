package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWAHealthQueueAndRequestActions(t *testing.T) {
	s, st := testServer(t)
	t.Cleanup(func() { waitSlowRequestWrites(t, s) })
	owner, err := s.auth.OpenSession(1, "проверка диагностики", "203.0.113.5", "проверка")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Enqueue("classify", "demo-queue", "", 5); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Truncate(time.Second)
	if err := st.AddSlowRequests([]store.SlowRequest{{At: stamp, Section: "files", Method: http.MethodGet,
		Source: "server", TotalMS: 420, BuildMS: 400}}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.RecentSlowRequests(1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("исходный замер: %v, %v", rows, err)
	}
	target := fmt.Sprintf("%d@%s", rows[0].ID, stamp.Format(time.RFC3339))
	for _, screen := range []string{"health", deskHealthSettings} {
		path := "/ui?screen=" + url.QueryEscape(screen)
		page := serve(s, asBrowser(http.MethodGet, path, "", owner))
		markup := page.Body.String()
		if page.Code != http.StatusOK || !strings.Contains(markup, `id="fold-slow-requests"`) ||
			!strings.Contains(markup, `id="body-slow-requests"`) || strings.Contains(markup, `id="sec-api-history"`) {
			t.Errorf("%s: нет единственной ленивой истории, HTTP %d", screen, page.Code)
		}
		if screen == "health" && (!strings.Contains(markup, "Ждут 1 · застряли 0") ||
			!strings.Contains(markup, `hx-get="/ui?screen=queue"`)) {
			t.Error("в сводке нет перехода к очереди")
		}
		part := serve(s, asBrowser(http.MethodGet, path+"&part="+slowRequestsPart, "", owner))
		if part.Code != http.StatusOK || !strings.Contains(part.Body.String(), "Критическая задержка") ||
			!strings.Contains(part.Body.String(), "slow_request_recheck") || !strings.Contains(part.Body.String(), "slow_request_close") ||
			!strings.Contains(part.Body.String(), "$refresh_fragment") {
			t.Errorf("%s: история без действий, HTTP %d", screen, part.Code)
		}
	}
	post := func(action, session, token string) int {
		values := url.Values{"action": {action}, "target": {target}, "screen": {deskHealthSettings}}
		r := asBrowser(http.MethodPost, "/do", values.Encode(), session)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		return serve(s, r).Code
	}
	limited, err := st.AddToken("действия без прав владельца", []string{"ui", "actions"})
	if err != nil {
		t.Fatal(err)
	}
	if code := post("slow_request_close", "", limited); code != http.StatusForbidden {
		t.Fatalf("закрытие без прав владельца вернуло HTTP %d", code)
	}
	for _, action := range []string{"slow_request_recheck", "slow_request_close"} {
		if code := post(action, owner, ""); code != http.StatusOK {
			t.Fatalf("%s вернуло HTTP %d", action, code)
		}
	}
	updated, err := st.SlowRequest(rows[0].ID, stamp.Format(time.RFC3339))
	if err != nil || updated.CheckedAt == "" || updated.ClosedAt == "" {
		t.Fatalf("замер не перепроверен или не закрыт: %+v, %v", updated, err)
	}
}
