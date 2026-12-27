package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"testing"
	"time"
)

func TestDeskReference(t *testing.T) {
	s, _ := testServer(t)
	start := time.Date(2026, 12, 28, 0, 0, 0, 0, time.Local)
	now := start.AddDate(0, 0, 4)
	nav := Component{}
	s.deskPlanner(&nav, "calendar:week", "2027-01-01", start, start.AddDate(0, 0, 7), now, []calendar.Event{{ID: "meeting", Calendar: "local", Start: now.Add(10 * time.Hour), End: now.Add(11 * time.Hour), Title: "План", Place: "Зал"}}, nil)
	if nav.Title != "Январь 2027" || nav.Caption != "неделя 53" || len(nav.Children) != 3 {
		t.Fatal(nav.Title, nav.Caption)
	}
	mini, sources, agenda := nav.Children[0], nav.Children[1], nav.Children[2]
	if mini.Children[4].Level != "selected" || mini.Children[5].Level != "period" || mini.Children[6].Actions[0].Target != "calendar:week~2027-01-03" || mini.Actions[0].Target != "calendar:week~2026-12-01" {
		t.Fatal("неверная неделя на границе года")
	}
	if len(sources.Children) != 1 || sources.Children[0].ID != "local" || len(agenda.Children) != 1 {
		t.Fatal("лишний источник или потеряно событие")
	}
	row := agenda.Children[0].Children[0]
	if row.Role != "local" || row.Actions[0].Target != "calendar:event~meeting" || row.Caption != "Зал" {
		t.Fatal(row)
	}
	if deskMailDay(now.Add(-time.Minute), now) != "Вчера" || deskMailDay(now, now) != "Сегодня" || deskMailDay(time.Time{}, now) != "" {
		t.Fatal("ошибка группировки")
	}
}
