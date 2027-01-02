package api

import (
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/web"
	"strings"
	"testing"
	"time"
)

func TestProjectColorCalendar(t *testing.T) {
	s, st := testServer(t)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	key := projectSwatches[60]
	get := func(addr string, opt screenOpt) *Document {
		d, e := s.buildScreenForPhone(addr, "", "", 0, false, false, opt)
		check(e)
		return d
	}
	pwa := func(o *screenOptions) { o.pwa = true }
	d := get(personalScreen+"~project", pwa)
	page, err := web.Render(toScreen(d))
	check(err)
	if strings.Count(string(page), `name="meeting_color"`) != 151 || !strings.Contains(string(page), key) {
		t.Fatal("нет палитры")
	}
	req := actionRequest{desk: true, Action: "personal_project", Target: "SIR~0", Params: map[string]string{"name": "Сириус", "owner": "Я", "phase": "В работе", "meeting_color": key}}
	_, err = s.execute(req)
	check(err)
	if !s.hasMeetingColor(key) {
		t.Fatal("нет метки в календаре")
	}
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)
	for _, event := range []calendar.Event{
		{ID: "one", Title: "Проектная встреча", Calendar: "local", Start: start, End: start.Add(time.Hour), RecurringID: "series"},
		{ID: "two", Title: "Продолжение", Calendar: "local", Start: start.AddDate(0, 0, 1), End: start.AddDate(0, 0, 1).Add(time.Hour), RecurringID: "series"},
		{ID: "other", Title: "Посторонняя", Calendar: "local", Start: start, End: start.Add(time.Hour)},
	} {
		check(st.SaveCalendarEvent(event))
	}
	ev, err := st.CalendarEvent("one")
	check(err)
	_, err = s.deskChangeMeeting(actionRequest{desk: true, Action: "desk_calendar_color", Target: "one", Params: map[string]string{"color": key, "version": meetingStamp(ev)}})
	check(err)
	addr := func(day string) string {
		return hub + "calendar:" + workToken(map[string]string{"month": "2026-12", "day": day}) + "@SIR"
	}
	list := func(d *Document) string {
		for _, c := range d.Components {
			if c.Title == "Встречи проекта" {
				b, e := json.Marshal(c)
				check(e)
				return string(b)
			}
		}
		return ""
	}
	for _, opt := range []screenOpt{deskLayout, pwa} {
		d := get(addr(""), opt)
		body := list(d)
		if !strings.Contains(body, "Продолжение") || strings.Contains(body, "Посторонняя") || strings.Count(body, "calendar:event~one") != 1 {
			t.Fatal(body)
		}
		if body = list(get(addr("2026-12-10"), opt)); !strings.Contains(body, "Проектная встреча") || strings.Contains(body, "Продолжение") {
			t.Fatal(body)
		}
	}
	ordinary, err := s.buildScreen(addr(""), "", "", 0)
	check(err)
	if list(ordinary) != "" {
		t.Fatal("приватные события в обычном ответе")
	}
	req.Target = "SIR~1"
	req.Params["meeting_color"] = "#bad"
	if _, err = s.execute(req); err == nil {
		t.Fatal("принят неверный цвет")
	}
	req.Params["meeting_color"] = ""
	_, err = s.execute(req)
	check(err)
	if list(get(addr(""), deskLayout)) != "" || s.meetingThemes()[meetingTheme(ev)] != key {
		t.Fatal("снятие цвета проекта изменило встречу")
	}
}
