package api

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskToday(t *testing.T) {
	s, st := testServer(t)
	now := time.Date(2031, 2, 5, 9, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return now }
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func(addr string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		check(err)
		return d
	}
	check(st.CreatePersonalProject("PROJ", "Сёма"))
	day := now.Format(time.DateOnly)
	check(st.SavePersonalTask(store.PersonalTask{ID: "TASK", Title: "Поиск", Project: "PROJ", Priority: 2, Due: day}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "NEXT", Title: "Завтра", Due: "2031-02-06"}))
	check(st.SaveWikiLinked(store.WikiPage{ID: "PAGE", Title: "План", Project: "PROJ"}, "TASK"))
	for _, ev := range []calendar.Event{
		{ID: "local", Title: "Работа", Calendar: "local", Start: now, End: now.Add(time.Hour)},
		{ID: "mail", Title: "Приглашение", Calendar: "local", Start: now.Add(30 * time.Minute), End: now.Add(time.Hour), InviteUID: "uid"},
		{ID: "cancel", Title: "Отменено", Calendar: "local", Start: now, End: now.Add(time.Hour), InviteUID: "void", InviteStatus: "Cancelled"},
	} {
		check(st.SaveCalendarEvent(ev))
	}
	addr := todayScreen + ":" + day
	d := get(addr)
	if len(d.Components) != 4 || d.Components[0].Style != "today-week" || len(d.Components[0].Children) != 7 || d.Components[0].Children[2].Style != "today" {
		t.Fatalf("неделя: %#v", d.Components)
	}
	open := d.Components[1].Children
	if len(open) != 1 || open[0].Title != "Поиск" || open[0].Caption != "Сёма" || len(open[0].Actions) != 3 || open[0].Actions[2].Target != wikiAddr("PAGE") {
		t.Fatalf("связи: %#v", open)
	}
	slots := d.Components[3].Children
	if len(slots) != 2 || slots[0].Role != "work" || slots[1].Role != "mail" {
		t.Fatalf("события: %#v", slots)
	}
	get(open[0].Actions[0].Target)
	get(d.ToolbarActions[0].Target)
	get(open[0].Actions[2].Target)
	tomorrow := get(d.Components[0].Children[3].Actions[0].Target)
	if rows := tomorrow.Components[1].Children; len(rows) != 1 || rows[0].Title != "Завтра" {
		t.Fatal(rows)
	}
	toggle := func(a Action) {
		t.Helper()
		back, err := s.personalActions(actionRequest{Action: a.Action, Target: a.Target, Screen: addr, desk: true})
		check(err)
		if back != addr {
			t.Fatal(back)
		}
	}
	toggle(open[0].Actions[1])
	done := get(addr).Components[2].Children
	if len(done) != 1 || done[0].Title != "Поиск" {
		t.Fatal(done)
	}
	toggle(done[0].Actions[1])
	if len(get(todayScreen).Components[1].Children) != 1 {
		t.Fatal("не возобновлена")
	}
	if _, err := s.buildScreenForPhone(todayScreen+":2031-02-31", "", "", 0, false, false, deskLayout); err == nil {
		t.Fatal("несуществующий день")
	}
	if _, err := s.buildScreenForPhone(todayScreen, "", "", 0, false, false); err == nil {
		t.Fatal("сводка не должна открываться вне Desk")
	}
}
