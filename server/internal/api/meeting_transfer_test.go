package api

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestTodayProjectTransfer(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2031, 3, 28, 10, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return now }
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Title: "Демо", Start: now, End: now.Add(time.Hour), Calendar: "local"}
	check(st.SaveCalendarEvent(e))
	check(st.SaveProject(store.PersonalProject{ID: "WORK", Name: "Пуск", MeetingColor: "blue", Owner: "Я", Phase: "В работе"}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "ROOT", Title: "Подготовить"}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "CHILD", Title: "Проверить", Parent: "ROOT"}))
	check(st.SaveWikiLinked(store.WikiPage{ID: "PAGE", Title: "Заметки", Body: "Оригинал"}, "ROOT"))
	check(st.SaveWikiLinked(store.WikiPage{ID: "OLD", Title: "Протокол"}, "ROOT"))
	check(st.BindMeeting(meetingKey(e), "", e.Title, 0, []string{"ROOT"}))
	get := func() Component {
		d, err := s.buildScreenForPhone(todayScreen, "", "", 0, false, false, deskLayout)
		check(err)
		return d.Components[3].Children[0]
	}
	event := get()
	if len(event.Children) != 4 || event.Caption != "Общий" {
		t.Fatal(event)
	}
	a := event.Menu[0]
	params := map[string]string{"confirmed": "true", "event": e.ID, "project": "WORK", "task_ROOT": "true", "task_CHILD": "false", "page_PAGE": "true"}
	req := actionRequest{desk: true, Action: a.Action, Target: a.Target, Screen: todayScreen, Params: params}
	if _, err := s.execute(req); err == nil {
		t.Fatal("разделена группа задач")
	}
	if get().Badge != "" {
		t.Fatal("сохранён частичный перенос")
	}
	params["task_CHILD"] = "true"
	_, err := s.execute(req)
	check(err)
	if _, err := s.execute(req); err == nil {
		t.Fatal("повтор устаревшей команды")
	}
	if got := get(); got.Badge != "WORK" || got.Tint != "blue" || len(got.Children) != 4 {
		t.Fatal(got)
	}
	for _, id := range []string{"ROOT", "CHILD"} {
		task, err := st.PersonalTask(id)
		check(err)
		if task.Project != "WORK" {
			t.Fatal(task)
		}
	}
	page, err := st.WikiPage("PAGE")
	check(err)
	old, err := st.WikiPage("OLD")
	check(err)
	links, err := st.WorkLinks()
	check(err)
	stored, err := st.CalendarEvent(e.ID)
	check(err)
	if old.Project != "" || page.Project != "WORK" || page.Body != "Оригинал" || page.Version != 2 || len(links) != 2 || !stored.Start.Equal(now) || stored.Calendar != "local" {
		t.Fatal(page, old, links, stored)
	}
	page.Project = ""
	if err := st.SaveWikiPage(page); err == nil {
		t.Fatal("обход обычной проверки переноса")
	}
}

func TestTodayWorkMoveGaps(t *testing.T) {
	s, _ := testServer(t)
	start := time.Date(2031, 3, 28, 10, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return start }
	schedule := Component{Meta: "09:00-18:00", Text: "10:00", Children: []Component{
		{ID: "a", Role: "work", Text: "14:00–15:00", Meta: "version", Menu: []Action{{}, {}}},
		{ID: "b", Role: "mail", Text: "14:00–14:30"},
		{ID: "c", Role: "mail", Text: "15:00–15:15"},
		{ID: "d", Role: "work", Text: "17:00–18:00", Meta: "version", Menu: []Action{{}, {}}},
		{ID: "e", Role: "mail", Text: "17:30–18:00"},
	}}
	s.suggestWorkMove(&schedule, start)
	if got := schedule.Children[0]; got.Subtitle != "15:15–16:15" || got.Menu[1].Confirm == "" || got.Menu[1].Value != "version" {
		t.Fatal(got)
	}
	if schedule.Children[3].Subtitle != "" {
		t.Fatal("перенос после рабочего дня")
	}
}
