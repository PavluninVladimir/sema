package api

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/web"
	"github.com/chromedp/chromedp"
)

func TestCalendarGrid(t *testing.T) {
	s, st := testServer(t)
	start := time.Date(2026, 12, 17, 17, 0, 0, 0, time.Local)
	for _, event := range []calendar.Event{
		{ID: "local", Calendar: "local", Title: "Местная", Start: start, End: start.Add(time.Hour)},
		{ID: "hidden", Calendar: "hidden", Title: "Скрытая", Start: start, End: start.Add(time.Hour)},
		{ID: "allday", Calendar: "local", Title: "Поездка", AllDay: true, StartDate: "2026-12-13", EndDate: "2026-12-15"},
	} {
		if err := st.SaveCalendarEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		screen       string
		days, blanks int
		markers      []string
	}{
		{"calendar:week~2026-12-17", 7, 0, []string{"17:00", "Весь день", "calendar:event~local"}},
		{"calendar:month~2026-12-17", 31, 1, []string{"calendar:week~2026-12-17"}},
		{"calendar:month~2024-02-01", 29, 3, []string{"2024-02-29"}},
	} {
		t.Run(tc.screen, func(t *testing.T) {
			doc, err := s.buildScreen(tc.screen, "", "", 0)
			if err != nil {
				t.Fatal(err)
			}
			html, err := web.Render(toScreen(doc))
			if err != nil {
				t.Fatal(err)
			}
			markup, err := url.PathUnescape(string(html))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(markup, `class="calendar-day`) != tc.days || strings.Count(markup, `class="calendar-blank"`) != tc.blanks {
				t.Fatalf("неверная сетка %s", tc.screen)
			}
			for _, marker := range tc.markers {
				if !strings.Contains(markup, marker) {
					t.Errorf("нет %q", marker)
				}
			}
			if strings.Contains(markup, "Скрытая") {
				t.Error("видно событие отключённого календаря")
			}
		})
	}
}

func TestBrowserCalendarGrid(t *testing.T) {
	serversBrowserOnly(t)
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := splashBrowser(t)
	for _, size := range []struct {
		w, h        int64
		x, y, width int
		// на ПК сетка во всё окно справа от меню: колонки посередине нет
		// с 18 декабря 2026, поэтому x — край меню плюс поле, а не середина
	}{{1440, 920, 300, 140, 1124}, {390, 844, 16, 162, 358}} {
		for _, tc := range []struct {
			screen string
			height int
		}{
			{"calendar:week~2026-12-17", 194}, {"calendar:month~2026-12-17", 244},
		} {
			if err := chromedp.Run(ctx, chromedp.EmulateViewport(size.w, size.h), chromedp.Navigate(srv.URL+"/#screen="+tc.screen)); err != nil {
				t.Fatal(err)
			}
			waitScreen(t, ctx, tc.screen)
			var box []float64
			if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const r=document.querySelector('.calendar-grid')?.getBoundingClientRect();return r?[r.x,r.width,r.height,r.y]:[]})()`, &box)); err != nil {
				t.Fatal(err)
			}
			if len(box) != 4 || box[3] != float64(size.y) || box[0] != float64(size.x) || box[1] != float64(size.width) || box[2] != float64(tc.height) {
				t.Errorf("%s x, ширина, высота, y %v", tc.screen, box)
			}
		}
	}

	if err := chromedp.Run(ctx, chromedp.Click(`.calendar-day time[datetime="2026-12-17"]`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "calendar:week~2026-12-17")
}
