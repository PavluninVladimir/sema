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
	for _, size := range []struct{ w, h int64 }{{1440, 920}, {390, 844}} {
		for _, tc := range []struct {
			screen, grid, cells string
			count               int
		}{
			{"calendar:week~2026-12-17", ".cp-timetable", ".cp-day-head .cp-day-number", 7},
			{"calendar:month~2026-12-17", ".cp-month", ".cp-date > a", 31},
		} {
			if err := chromedp.Run(ctx, chromedp.EmulateViewport(size.w, size.h), chromedp.Navigate(srv.URL+"/#screen="+tc.screen)); err != nil {
				t.Fatal(err)
			}
			waitScreen(t, ctx, tc.screen)
			grid := `[data-calendar-parity] ` + tc.grid
			mailPoll(t, ctx, "видимая сетка календаря", `document.querySelector(`+jsString(grid)+`)?.getClientRects().length > 0`)
			var geometry struct {
				Cells    int
				Problems []string
			}
			if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
				const grid = document.querySelector(`+jsString(grid)+`), box = grid.getBoundingClientRect();
				const pane = grid.closest('.cp-pane').getBoundingClientRect();
				const header = grid.closest('.cp-main').querySelector('.cp-planner-head').getBoundingClientRect();
				const problems = [];
				if (Math.abs(box.left - pane.left) > 1 || Math.abs(box.width - pane.width) > 1)
					problems.push('сетка не заполняет колонку');
				if (box.top < header.bottom - 1 || box.height <= 0 || box.right > innerWidth + 1)
					problems.push('сетка за пределами видимой области');
				if (document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)
					problems.push('горизонтальная прокрутка вышла за пределы сетки');
				if (grid.matches('.cp-timetable')) {
					const axis = grid.querySelector('.cp-axis');
					if (axis.childElementCount !== 24 || Math.abs(axis.firstElementChild.getBoundingClientRect().height - 48) > 1)
						problems.push('неверная шкала часов');
				}
				return {cells:grid.querySelectorAll(`+jsString(tc.cells)+`).length, problems};
			})()`, &geometry)); err != nil {
				t.Fatal(err)
			}
			if len(geometry.Problems) != 0 || geometry.Cells != tc.count {
				t.Errorf("%s на ширине %d: %v, дней %d вместо %d", tc.screen, size.w, geometry.Problems, geometry.Cells, tc.count)
			}
		}
	}

	mailClick(t, ctx, `.cp-month .cp-date a[href="#screen=calendar%3Aweek~2026-12-17"]`)
	waitScreen(t, ctx, "calendar:week~2026-12-17")
}
