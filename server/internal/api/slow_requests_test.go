package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/chromedp/chromedp"
)

func waitSlowRequestWrites(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.slowRequests.mu.Lock()
		writing := s.slowRequests.writing
		s.slowRequests.mu.Unlock()
		if !writing {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("журнал долгих запросов не успел сохранить замеры")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSlowRequestHistory(t *testing.T) {
	s, st := testServer(t)
	t.Cleanup(func() { waitSlowRequestWrites(t, s) })
	h := s.Handler()
	send := func(body, remote, origin string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://localhost"+browserTimingPath, strings.NewReader(body))
		r.RemoteAddr = remote
		r.Header.Set("HX-Request", "true")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, sample := range []struct {
		section               string
		total, server, status int
	}{
		{"files", 99, 40, 204},
		{"files", 100, 40, 204},
		{"files", 200, 30, 204},
		{"files", 201, 140, 204},
		{"files", 320, 301, 204},
		{"mail:private", 600, 70, 400},
		{"files", 300, 301, 400},
	} {
		body := fmt.Sprintf(`{"section":%q,"method":"GET","total_ms":%d,"server_ms":%d}`, sample.section, sample.total, sample.server)
		if got := send(body, "127.0.0.1:8080", "http://localhost"); got != sample.status {
			t.Errorf("замер %s → HTTP %d, ждали %d", body, got, sample.status)
		}
	}
	body := `{"section":"inbox","method":"GET","total_ms":600,"server_ms":70}`
	if got := send(body, "192.0.2.5:8080", "http://localhost"); got != http.StatusUnauthorized {
		t.Errorf("запрос без сессии: HTTP %d", got)
	}
	if got := send(body, "127.0.0.1:8080", "https://example.test"); got != http.StatusForbidden {
		t.Errorf("чужой адрес: HTTP %d", got)
	}

	r := httptest.NewRequest(http.MethodGet, "/ui?screen=health&secret=fixture-private", nil)
	timing, r := startTiming(r)
	timing.section = timingSection(r.URL.Query().Get("screen"))
	timing.start = time.Now().Add(-400 * time.Millisecond)
	timing.build = 390 * time.Millisecond
	s.stopTiming(timing, r)
	waitSlowRequestWrites(t, s)
	rows, err := st.RecentSlowRequests(30)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || rows[0].Source != "server" || rows[0].BuildMS != 390 ||
		rows[1].TotalMS != 201 || rows[2].TotalMS != 200 || rows[3].TotalMS != 100 {
		t.Fatalf("неверная история: %+v", rows)
	}
	page := doRequest(s, http.MethodGet, "/ui?screen=health", "", "127.0.0.1:8080", "")
	if page.Code != http.StatusOK || page.Header().Get(timingSectionHeader) != "health" {
		t.Fatalf("экран Здоровье: HTTP %d, заголовок %q", page.Code, page.Header().Get(timingSectionHeader))
	}
	health := page.Body.String()
	if !strings.Contains(health, "Долгие запросы") {
		t.Fatal("на Здоровье нет раздела долгих запросов")
	}
	if strings.Contains(health, "Скорость экрана · неделя") || strings.Contains(health, "health-vitals") {
		t.Fatal("на Здоровье показана недельная статистика скорости вместо одного журнала долгих запросов")
	}
	part := doRequest(s, http.MethodGet, "/ui?screen=health&part="+slowRequestsPart, "", "127.0.0.1:8080", "")
	if part.Code != http.StatusOK {
		t.Fatalf("раздел истории: HTTP %d", part.Code)
	}
	markup := part.Body.String()
	for _, text := range []string{"Файлы", "Здоровье", "Браузер", "Сервер", "Сборка 390 мс", "SQLite 0 мс (самый долгий 0 мс)",
		"100 мс · Предупреждение", "200 мс · Предупреждение", "201 мс · Критическая задержка"} {
		if !strings.Contains(markup, text) {
			t.Errorf("в истории отсутствует %q", text)
		}
	}
	if strings.Contains(markup, "fixture-private") || strings.Contains(markup, "mail:private") {
		t.Fatal("в журнал попали данные адреса")
	}
}

func TestBrowserReportsSlowResponseOnHealth(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	t.Cleanup(func() { waitSlowRequestWrites(t, s) })
	h := s.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ui" && r.URL.Query().Get("screen") == "files" {
			time.Sleep(420 * time.Millisecond)
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, closeBrowser := chromedp.NewContext(context.Background())
	defer closeBrowser()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.Navigate(srv.URL+"/#screen=files")); err != nil {
		if strings.Contains(err.Error(), "executable") || strings.Contains(err.Error(), "not found") {
			t.Skipf("Chrome не найден: %v", err)
		}
		t.Fatal(err)
	}
	waitScreen(t, ctx, "files")
	var browserEvent store.SlowRequest
	deadline := time.Now().Add(5 * time.Second)
	for browserEvent.Source == "" && time.Now().Before(deadline) {
		rows, err := s.eng.Store().RecentSlowRequests(30)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Source == "browser" && row.Section == "files" {
				browserEvent = row
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if browserEvent.TotalMS-browserEvent.ServerMS < 350 {
		t.Fatalf("браузер не записал задержку за пределами сборки: %+v", browserEvent)
	}
	if err := chromedp.Run(ctx, chromedp.Evaluate(`htmx.ajax('GET', '/ui?screen=health', {target: '#window'}) && true`, nil)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "health")
	var shown bool
	if err := chromedp.Run(ctx, chromedp.Click("#fold-slow-requests summary", chromedp.ByQuery), chromedp.Poll(`(() => {
		const history = document.querySelector('#body-slow-requests');
		return history != null && history.textContent.includes('Файлы') && history.textContent.includes('Критическая задержка');
	})()`, &shown, chromedp.WithPollingTimeout(5*time.Second))); err != nil || !shown {
		t.Fatalf("замер не показан на экране Здоровье: %v", err)
	}
}

func TestSlowRequestRecheckAndClose(t *testing.T) {
	s, st := testServer(t)
	stamp := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := st.SetSetting("digest.seen", stamp); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSlowRequests([]store.SlowRequest{
		{At: time.Now(), Section: "inbox", Method: http.MethodGet, Source: "server", TotalMS: 4797, BuildMS: 4766, SQLMS: 1},
		{At: time.Now(), Section: "files", Method: http.MethodPost, Source: "server", TotalMS: 2250},
		{At: time.Now(), Section: "files", Method: http.MethodGet, Source: "browser", TotalMS: 999},
	}); err != nil {
		t.Fatal(err)
	}
	parts := func() []Component {
		t.Helper()
		blocks, err := s.slowRequestsFragment("health", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return blocks
	}
	var recheck, closeRow Action
	for _, block := range parts() {
		if block.Subtitle != "Почта · Открытие · Сервер" {
			continue
		}
		for _, action := range block.Actions {
			switch action.Label {
			case "Перепроверить":
				recheck = action
			case "Закрыть":
				closeRow = action
			}
		}
	}
	if recheck.Action == "" || closeRow.Action == "" {
		t.Fatal("у серверного открытия отсутствует перепроверка или закрытие")
	}
	if _, err := s.execute(actionRequest{Action: recheck.Action, Target: recheck.Target}); err != nil {
		t.Fatal(err)
	}
	if before := st.Setting("digest.seen", ""); before != stamp {
		t.Fatalf("проверка сдвинула отметку захода в почту: %q", before)
	}
	blocks := parts()
	if dump := fmt.Sprint(blocks); !strings.Contains(dump, "Контрольный замер") || !strings.Contains(dump, "4797 мс") {
		t.Fatalf("не показан новый или исходный замер: %v", blocks)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.execute(actionRequest{Action: closeRow.Action, Target: closeRow.Target}); err != nil {
			t.Fatal(err)
		}
	}
	for _, block := range parts() {
		for _, action := range block.Actions {
			if action.Action == recheck.Action {
				t.Errorf("в перепроверку попали действия, браузерный замер или закрытая запись: %q", block.Subtitle)
			}
		}
		if block.Subtitle == "Почта · Открытие · Сервер" {
			t.Error("закрытый запрос остался в активном списке")
		}
		if block.Title == "Закрытые" && strings.Contains(fmt.Sprint(block.Children), "4797 мс") {
			return
		}
	}
	t.Fatal("исходный замер исчез из закрытых")
}
