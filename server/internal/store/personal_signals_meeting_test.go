package store

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func TestPersonalSignalMeeting(t *testing.T) {
	for _, end := range []string{"detach", "delete", "cancel", "snooze", "all-day", "done"} {
		t.Run(end, func(t *testing.T) {
			s := testStore(t)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now().UTC().Truncate(time.Second).Add(3 * time.Hour)
			e := calendar.Event{ID: "EV", Calendar: "local", Title: "Test", Start: start, End: start.Add(time.Hour)}
			check(s.SaveCalendarEvent(e))
			k := MeetingKey{Source: e.Calendar, Event: e.ID}
			task := PersonalTask{ID: "AAA", Title: "Personal"}
			check(s.SavePersonalTask(task))
			task.Version = 1
			task.NewSignal = &PersonalSignal{Event: e.ID, Minutes: 10, Mode: "system", Zone: "UTC"}
			if s.SavePersonalTask(task) == nil {
				t.Fatal("unlinked event accepted")
			}
			check(s.BindMeeting(k, "", e.Title, 0, []string{task.ID}))
			check(s.SavePersonalTask(task))
			task.Version++
			check(s.SavePersonalTask(task))
			task.Version++
			task.NewSignal = nil
			check(s.BindMeeting(k, "", e.Title, 1, []string{task.ID}))
			assertAt := func(start time.Time) int64 {
				t.Helper()
				list, err := s.PersonalSignals()
				check(err)
				if len(list[task.ID]) != 1 {
					t.Fatalf("expected one signal: %#v", list)
				}
				a := list[task.ID][0]
				if a.At != start.Unix()-600 || a.Event != k.Event || a.Minutes != 10 {
					t.Fatalf("wrong time: %#v", a)
				}
				return a.ID
			}
			id := assertAt(start)
			e.Revision = 1
			e.Start = start.Add(time.Hour)
			e.End = e.Start.Add(time.Hour)
			check(s.SaveCalendarEvent(e))
			if id != assertAt(e.Start) {
				t.Fatal("signal id changed")
			}
			e.Revision++
			switch end {
			case "detach":
				check(s.BindMeeting(k, "", e.Title, 2, nil))
			case "delete":
				check(s.DeleteCalendarEvent(e.ID, e.Revision))
			case "cancel":
				e.InviteStatus = "Cancelled"
				check(s.SaveCalendarEvent(e))
			case "all-day":
				e.AllDay = true
				e.StartDate = e.Start.Format(time.DateOnly)
				e.EndDate = e.Start.AddDate(0, 0, 1).Format(time.DateOnly)
				check(s.SaveCalendarEvent(e))
			case "done":
				task.Done = true
				check(s.SavePersonalTask(task))
			case "snooze":
				_, n, err := s.FireSignal(e.Start.Add(-10 * time.Minute))
				check(err)
				if n == nil {
					t.Fatal("missing signal")
				}
				check(s.SettleSignal(id, e.Start.Unix()-300))
				check(s.DeleteCalendarEvent(e.ID, e.Revision))
				list, err := s.PersonalSignals()
				check(err)
				if a := list[task.ID][0]; a.At != e.Start.Unix()-300 || a.Event != "" {
					t.Fatal(a)
				}
				return
			}
			list, err := s.PersonalSignals()
			check(err)
			if len(list) != 0 {
				t.Fatal(list)
			}
			var n int
			check(s.db.QueryRow("SELECT count(*) FROM meeting_signals").Scan(&n))
			if n != 0 {
				t.Fatal("orphaned link")
			}
		})
	}
}

func TestPersonalSignalFullSync(t *testing.T) {
	s := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().UTC().Truncate(time.Second).Add(6 * time.Hour)
	e := calendar.Event{Calendar: "remote", RemoteID: "server-uid", Title: "Test", Start: start, End: start.Add(time.Hour)}
	sync := func(events ...calendar.Event) {
		check(s.ApplyCalendarChanges("remote", calendar.Changes{Events: events}, true, time.Now()))
	}
	sync(e)
	events, err := s.CalendarEvents(start.Add(-time.Hour), e.End)
	check(err)
	task := PersonalTask{ID: "ABC", Title: "Test"}
	check(s.SavePersonalTask(task))
	id := events[0].ID
	check(s.BindMeeting(MeetingKey{Source: "remote", Event: id}, "", "Test", 0, []string{task.ID}))
	task.Version = 1
	task.NewSignal = &PersonalSignal{Event: id, Mode: "system", Zone: "UTC"}
	check(s.SavePersonalTask(task))
	e.Start = e.Start.Add(-time.Hour)
	e.RemoteVersion = "2"
	sync(e)
	list, err := s.PersonalSignals()
	check(err)
	if len(list[task.ID]) != 1 || list[task.ID][0].At != e.Start.Unix() {
		t.Fatal(list)
	}
	sync()
	list, err = s.PersonalSignals()
	check(err)
	if len(list) != 0 {
		t.Fatal(list)
	}
}
