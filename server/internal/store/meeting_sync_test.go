package store

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func TestRemoteMeetingChangesKeepProjectAndDocuments(t *testing.T) {
	s := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.CreatePersonalProject("WORK", "Отчёт"))
	start := time.Date(2035, 3, 28, 10, 0, 0, 0, time.Local)
	e := calendar.Event{Calendar: "google:one", RemoteID: "slot", RemoteVersion: "1", Title: "Отчёт", Start: start, End: start.Add(time.Hour)}
	sync := func(changes calendar.Changes, full bool) {
		t.Helper()
		check(s.ApplyCalendarChanges(e.Calendar, changes, full, start))
	}
	sync(calendar.Changes{Events: []calendar.Event{e}}, true)
	events, err := s.CalendarEvents(start.Add(-time.Hour), e.End)
	check(err)
	k := MeetingKey{Source: e.Calendar, Event: events[0].ID}
	task := PersonalTask{ID: "OPEN", Title: "Отправить", Project: "WORK", Due: "2035-03-29", Reminder: "За день", Zone: "UTC", Checks: []CheckItem{{Text: "Оригинал"}}}
	check(s.SavePersonalTask(task))
	check(s.SavePersonalTask(PersonalTask{ID: "DONE", Title: "Готово", Project: "WORK", Due: "2035-03-30", Done: true}))
	check(s.SaveWikiLinked(WikiPage{ID: "PAGE", Project: "WORK", Title: "Итоги", Body: "Оригинал"}, "OPEN"))
	check(s.BindMeeting(k, "WORK", e.Title, 0, []string{"OPEN", "DONE"}))
	get := func(id string) PersonalTask { t.Helper(); v, err := s.PersonalTask(id); check(err); return v }
	e.Start, e.End, e.RemoteVersion = e.Start.AddDate(0, 0, 3), e.End.AddDate(0, 0, 3), "2"
	sync(calendar.Changes{Events: []calendar.Event{e}}, false)
	sync(calendar.Changes{Events: []calendar.Event{e}}, false)
	if got := get("OPEN"); got.Due != "2035-04-01" || got.Version != 2 {
		t.Fatalf("перенос или повтор: %+v", got)
	}
	if reminder, ok := s.OpenNotificationByKey("personal:OPEN"); !ok || reminder.RemindAt != "2035-03-31T09:00:00Z" {
		t.Fatalf("напоминание: %+v", reminder)
	}
	sync(calendar.Changes{}, true)
	check(s.ApplyCalendarChanges("google:two", calendar.Changes{Cancelled: []string{"slot"}}, false, start))
	if got := get("OPEN"); got.Done {
		t.Fatal("неполная выборка или чужой источник отменили задачу")
	}
	sync(calendar.Changes{Cancelled: []string{"slot"}}, false)
	sync(calendar.Changes{Cancelled: []string{"slot"}}, false)
	if got := get("OPEN"); !got.Done || !got.Cancelled || got.Version != 3 || got.Checks[0].Done {
		t.Fatal(got)
	}
	if got := get("DONE"); !got.Done || got.Cancelled || got.Due != "2035-03-30" || got.Version != 1 {
		t.Fatal(got)
	}
	if _, ok := s.OpenNotificationByKey("personal:OPEN"); ok {
		t.Fatal("напоминание осталось после отмены")
	}
	page, err := s.WikiPage("PAGE")
	check(err)
	links, err := s.WorkLinks()
	check(err)
	bindings, err := s.MeetingBindings()
	check(err)
	b := bindings[k]
	if page.Body != "Оригинал" || page.Project != "WORK" || len(links) != 1 || !b.Cancelled || b.Project != "WORK" || len(b.Tasks) != 2 {
		t.Fatal(page, links, b)
	}
}

func TestExchangeSyncOnlyConfirmedOccurrences(t *testing.T) {
	s := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	event := calendar.Event{ID: "first", Calendar: "ews:work", RemoteID: "remote", InviteUID: "uid", Start: time.Date(2031, 4, 1, 10, 0, 0, 0, time.Local)}
	check(s.SavePersonalTask(PersonalTask{ID: "TASK", Title: "Отчёт", Due: "2031-04-04"}))
	check(s.BindMeeting(MeetingKey{Source: event.Calendar, Event: event.ID}, "", "Встреча", 0, []string{"TASK"}))
	next := event
	next.ID = "second"
	next.Start = next.Start.AddDate(0, 0, 2)
	sync := func(items ...calendar.Event) {
		t.Helper()
		check(s.SyncExchangeMeetings("work", []calendar.Event{event}, items))
	}
	get := func() PersonalTask { t.Helper(); task, err := s.PersonalTask("TASK"); check(err); return task }
	other := next
	other.Calendar = "ews:other"
	other.InviteStatus = "Cancelled"
	sync()
	sync(other)
	sync(next, event)
	repeat := next
	repeat.RecurringID = "Exception"
	sync(repeat)
	if task := get(); task.Done || task.Version != 1 {
		t.Fatal(task)
	}
	sync(next)
	sync(next)
	links, err := s.TaskMeetings("TASK")
	check(err)
	if task := get(); task.Due != "2031-04-06" || task.Version != 2 || len(links) != 1 || links[0].Event != "second" {
		t.Fatal(task, links)
	}
	next.InviteStatus = "Cancelled"
	check(s.SyncExchangeMeetings("work", nil, []calendar.Event{next}))
	check(s.SyncExchangeMeetings("work", nil, []calendar.Event{next}))
	if task := get(); !task.Cancelled || !task.Done || task.Version != 3 {
		t.Fatal(task)
	}
}
