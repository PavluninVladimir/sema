package api

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskMeetingLinksLifecycle(t *testing.T) {
	s, st := testServer(t)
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
	start := time.Date(2031, 3, 28, 10, 0, 0, 0, time.Local)
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Calendar: "local", Title: "Проверка", Start: start, End: start.Add(time.Hour), Zone: "Europe/Samara"}
	check(st.SaveCalendarEvent(e))
	current := func() calendar.Event { t.Helper(); event, err := st.CalendarEvent(e.ID); check(err); return event }
	e = current()
	for _, id := range []string{"ONE", "TWO"} {
		check(st.SaveProject(store.PersonalProject{ID: id, Name: id, MeetingColor: "red", Phase: "В работе", Owner: "Я"}))
	}
	check(st.SavePersonalTask(store.PersonalTask{ID: "TASK", Title: "Перенести", Project: "ONE", Due: "2031-04-02", Checks: []store.CheckItem{{Text: "Открытый пункт"}}}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "STAY", Title: "Оставить", Project: "ONE", Due: "2031-04-03"}))
	check(st.SaveWikiLinked(store.WikiPage{ID: "PAGE", Title: "План", Body: "Оригинал", Project: "ONE"}, "TASK"))
	addr := "calendar:links~" + e.ID
	if _, err := s.buildScreen(addr, "", "", 0); err == nil {
		t.Fatal("доступ без владельца")
	}
	form := func(addr string) Component {
		t.Helper()
		for _, c := range get(addr).Components {
			if c.Type == "form" {
				return c
			}
		}
		t.Fatal("нет формы")
		return Component{}
	}
	if f := form(addr); f.Fields[0].Value != "" || f.Fields[0].OptionLabels[0] != "Общий · по умолчанию" {
		t.Fatal(f.Fields)
	}
	for _, id := range []string{"TASK", "STAY"} {
		a := form(addr).Submit
		req := actionRequest{desk: true, Action: a.Action, Target: a.Target, Screen: addr, Params: map[string]string{"project": "ONE", "add_task": id}}
		_, err := s.execute(req)
		check(err)
		if _, err := s.execute(req); err == nil {
			t.Fatal("устаревшая форма")
		}
	}
	idx, err := s.meetingIndex()
	check(err)
	if p := idx.project(e); p.ID != "ONE" || p.MeetingColor != "red" {
		t.Fatal(p)
	}
	if p := idx.project(calendar.Event{ID: e.ID, Calendar: "ews:other"}); p.ID != "" {
		t.Fatal("смешаны источники")
	}
	for _, p := range []string{"ONE", "TWO"} {
		events, err := s.projectEvents(&Document{deskLive: true}, start, start.Add(time.Hour), p, "")
		check(err)
		if (len(events) == 1) != (p == "ONE") {
			t.Fatal(p, events)
		}
	}
	shift := "calendar:shift~" + e.ID + "~" + meetingStamp(e) + "~2031-03-31T10:00~2031-03-31T11:00"
	f := form(shift)
	if len(f.Fields) != 2 || f.Fields[0].Value != "true" || f.Fields[1].Value != "true" {
		t.Fatal(f.Fields)
	}
	_, err = s.execute(actionRequest{desk: true, Action: f.Submit.Action, Screen: shift, Target: f.Submit.Target, Params: map[string]string{"shift_TASK": "true", "shift_STAY": "false"}})
	check(err)
	task := func(id string) store.PersonalTask {
		t.Helper()
		item, err := st.PersonalTask(id)
		check(err)
		return item
	}
	if task("TASK").Due != "2031-04-05" || task("STAY").Due != "2031-04-03" {
		t.Fatal("сроки", task("TASK"), task("STAY"))
	}
	e = current()
	// Принудительный конфликт версии задачи должен откатить локальное событие.
	c, err := s.meetingChange(e, e, true, nil)
	check(err)
	stale := task("STAY")
	stale.Title = "Актуальная"
	check(st.SavePersonalTask(stale))
	if err := st.DeleteCalendarEventWithTasks(e.ID, e.Revision, c); !errors.Is(err, store.ErrCalendarRevision) {
		t.Fatal(err)
	}
	e = current()
	if task("TASK").Done {
		t.Fatal("частичное удаление")
	}
	_, err = s.execute(actionRequest{desk: true, Action: "desk_calendar_delete", Target: e.ID, Screen: "calendar:day~2031-03-31", Params: map[string]string{"confirmed": "true", "mode": "personal", "scope": "single", "version": meetingStamp(e)}})
	check(err)
	cancelled := task("TASK")
	if !cancelled.Done || !cancelled.Cancelled || !task("STAY").Cancelled || cancelled.Checks[0].Done {
		t.Fatal(cancelled)
	}
	page, err := st.WikiPage("PAGE")
	check(err)
	rows, err := st.DayTasks(start.AddDate(0, 0, 8))
	check(err)
	links, err := st.MeetingBindings()
	check(err)
	b := links[meetingKey(e)]
	if page.Body != "Оригинал" || len(rows) != 1 || len(rows[0].Pages) != 1 || !b.Cancelled || len(b.Tasks) != 2 || b.Project != "ONE" {
		t.Fatal(page, rows, b)
	}
	cancelled.Done = false
	check(st.SavePersonalTask(cancelled))
	if task("TASK").Cancelled {
		t.Fatal("отмена осталась после возврата в работу")
	}
}

func TestPWACalendarMeetingLinksOwner(t *testing.T) {
	s, st := testServer(t)
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	when := time.Now().Truncate(time.Hour)
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Calendar: "local", Title: "Моя встреча", Start: when, End: when.Add(time.Hour)}
	if err := st.SaveCalendarEvent(e); err != nil {
		t.Fatal(err)
	}
	if err := st.CreatePersonalProject("WORK", "Обсуждения"); err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/pwa/calendar"
	screen := "calendar:links~" + e.ID
	url := endpoint + "?screen=" + screen
	if anon := serve(s, asBrowser("GET", url, "", "")); anon.Code == 200 {
		t.Fatal("доступ без сессии")
	}
	r := serve(s, asBrowser("GET", url, "", owner))
	var doc Document
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &doc) != nil {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, part := range doc.Components {
		if part.ID != "meeting-links" {
			continue
		}
		raw, err := json.Marshal(actionRequest{Action: part.Submit.Action, Target: part.Submit.Target, Screen: screen, Params: map[string]string{"project": "WORK"}})
		if err != nil {
			t.Fatal(err)
		}
		req := asBrowser("POST", endpoint, string(raw), owner)
		req.Header.Set("Content-Type", "application/json")
		if out := serve(s, req); out.Code != 200 {
			t.Fatal(out.Code, out.Body.String())
		}
		links, err := st.MeetingBindings()
		if err != nil || links[meetingKey(e)].Project != "WORK" {
			t.Fatal(links, err)
		}
		return
	}
	t.Fatal("не получена форма проекта")
}

func TestShiftConfirmationRejectsChangedDeadline(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2031, 3, 28, 10, 0, 0, 0, time.Local)
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Calendar: "local", Title: "Встреча", Start: start, End: start.Add(time.Hour)}
	check(st.SaveCalendarEvent(e))
	e, err := st.CalendarEvent(e.ID)
	check(err)
	task := store.PersonalTask{ID: "TASK", Title: "Проверить", Due: "2031-04-02"}
	check(st.SavePersonalTask(task))
	check(st.BindMeeting(meetingKey(e), "", e.Title, 0, []string{task.ID}))
	shift := "calendar:shift~" + e.ID + "~" + meetingStamp(e) + "~2031-03-31T10:00~2031-03-31T11:00"
	doc, err := s.buildScreenForPhone(shift, "", "", 0, false, false, deskLayout)
	check(err)
	form := doc.Components[len(doc.Components)-1]
	task.Version = 1
	task.Due = "2031-04-07"
	check(st.SavePersonalTask(task))
	_, err = s.execute(actionRequest{desk: true, Action: form.Submit.Action, Screen: shift, Target: form.Submit.Target, Params: map[string]string{"shift_TASK": "true"}})
	if !errors.Is(err, store.ErrCalendarRevision) {
		t.Fatalf("устаревшая форма: %v", err)
	}
	after, err := st.CalendarEvent(e.ID)
	check(err)
	current, err := st.PersonalTask(task.ID)
	check(err)
	if !after.Start.Equal(start) || current.Due != task.Due {
		t.Fatal(after, current)
	}
}

func TestExchangeMovedOccurrenceRetainsLinks(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.CreatePersonalProject("WORK", "Отчёт"))
	check(st.SavePersonalTask(store.PersonalTask{ID: "TASK", Project: "WORK", Title: "Подготовить", Due: "2031-04-04"}))
	check(st.SaveWikiLinked(store.WikiPage{ID: "DOC", Project: "WORK", Title: "Итоги", Body: "Оригинал"}, "TASK"))
	start := time.Date(2031, 4, 2, 10, 0, 0, 0, time.Local)
	e := calendar.Event{Calendar: "ews:office", RemoteID: "item", RemoteVersion: "version", Title: "Отчёт", Start: start, End: start.Add(time.Hour)}
	e.ID = engine.ExchangeEventID("office", e.RemoteID, e.Start)
	check(st.BindMeeting(meetingKey(e), "WORK", e.Title, 0, []string{"TASK"}))
	scope := deskSourceKey{name: "office", login: "a@b", auth: "ews"}
	key := scope
	key.from, key.to = start.AddDate(0, 0, -1), start.AddDate(0, 0, 5)
	cache := &s.deskData.meetings
	cache.entries = map[deskSourceKey]*deskResult[calendar.Event]{key: {items: []calendar.Event{e}}}
	for _, nextStart := range []time.Time{start.Add(time.Hour), start.AddDate(0, 0, 2)} {
		next := e
		next.Start, next.End = nextStart, nextStart.Add(time.Hour)
		change, err := s.meetingChange(e, next, false, nil)
		check(err)
		if change == nil {
			change = &store.MeetingChange{Key: meetingKey(e)}
		}
		change.ExchangeIDs = s.deskData.projectAcceptedMove(scope, e, next.Start, next.End, false)
		check(st.RecordExchangeChange(change))
		next.ID = engine.ExchangeEventID("office", next.RemoteID, next.Start)
		next.RemoteVersion = ""
		links, err := st.MeetingBindings()
		check(err)
		b := links[meetingKey(next)]
		if len(links) != 1 || b.Project != "WORK" || len(b.Tasks) != 1 || cache.entries[key].items[0].ID != next.ID {
			t.Fatal(links, next)
		}
		e = next
	}
	task, err := st.PersonalTask("TASK")
	check(err)
	if task.Due != "2031-04-06" {
		t.Fatal(task)
	}
	change, err := s.meetingChange(e, e, true, nil)
	check(err)
	check(st.RecordExchangeChange(change))
	task, err = st.PersonalTask(task.ID)
	check(err)
	page, err := st.WikiPage("DOC")
	check(err)
	meetings, err := st.TaskMeetings(task.ID)
	check(err)
	if !task.Cancelled || !task.Done || page.Body != "Оригинал" || len(meetings) != 1 || meetings[0].Event != e.ID || !meetings[0].Cancelled {
		t.Fatal(task, page, meetings)
	}
}
