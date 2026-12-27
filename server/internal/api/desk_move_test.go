package api

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"testing"
	"time"
)

func TestDeskMoveAndColor(t *testing.T) {
	s, st := testServer(t)
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Calendar: "local", Start: start, End: start.Add(time.Hour), Title: "Example", Notes: "keep", Zone: "Europe/Samara"}
	if err := st.SaveCalendarEvent(e); err != nil {
		t.Fatal(err)
	}
	e, err := st.CalendarEvent(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]string{"version": meetingStamp(e), "scope": "single", "start": "2026-12-23T09:30", "end": "2026-12-23T10:30", "color": "purple"}
	req := actionRequest{desk: true, ctx: context.Background(), Action: "desk_calendar_color", Target: e.ID, Params: params}
	if _, err := s.deskRefresh(req); err != nil || s.meetingThemes()[meetingTheme(e)] != "purple" {
		t.Fatal(err)
	}
	req.Action = "desk_calendar_move"
	reject := func() {
		t.Helper()
		if _, err := s.deskChangeMeeting(req); err == nil {
			t.Fatal("unconfirmed or stale change")
		}
	}
	reject()
	params["confirmed"] = "true"
	req.desk = false
	reject()
	req.desk = true
	params["scope"] = "series"
	reject()
	params["scope"] = "single"
	params["end"] = "2026-12-23T09:29"
	reject()
	params["end"] = "2026-12-23T10:30"
	if _, err := s.deskRefresh(req); err != nil {
		t.Fatal(err)
	}
	reject()
	moved, err := st.CalendarEvent(e.ID)
	if err != nil || moved.Notes != "keep" || !moved.Start.Equal(start.Add(23*time.Hour+30*time.Minute)) || moved.End.Sub(moved.Start) != time.Hour || s.meetingThemes()[meetingTheme(moved)] != "purple" {
		t.Fatal(err, moved)
	}
	params["version"] = meetingStamp(moved)
	params["color"] = ""
	req.Action = "desk_calendar_color"
	if _, err := s.deskRefresh(req); err != nil || len(s.meetingThemes()) != 0 {
		t.Fatal(err)
	}
	e.Calendar = "ews:office"
	e.RemoteID = "opaque"
	e.RemoteVersion = "ck"
	e.InviteUID = "uid"
	e.RecurringID = "Occurrence"
	if s.deskMoveKind(e) != "" {
		t.Fatal("attendee allowed to reschedule")
	}
	other := e
	other.RemoteID = "another"
	if meetingTheme(e) != meetingTheme(other) {
		t.Fatal("lost series color")
	}
	other.Calendar = "ews:other"
	if meetingTheme(e) == meetingTheme(other) {
		t.Fatal("cross-account theme")
	}
}

func TestDeskMoveImmediateSnapshot(t *testing.T) {
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	e := calendar.Event{ID: "ews-1", Calendar: "ews:a", RemoteVersion: "before", Start: start, End: start.Add(time.Hour), InviteUID: "i", RecurringID: "Occurrence"}
	other := e
	other.ID = "ews-2"
	other.Start = start.AddDate(0, 0, 1)
	other.End = other.Start.Add(time.Hour)
	exception := other
	exception.ID = "ee"
	exception.RecurringID = "Exception"
	prior := []calendar.Event{e, other, exception}
	scope := deskSourceKey{name: "a", login: "a@a", auth: "ews"}
	key := scope
	key.from = start.AddDate(0, -1, 0)
	key.to = start.AddDate(0, 1, 0)
	different := key
	different.login = "b@b"
	var d deskSources
	m := &d.meetings
	m.entries = map[deskSourceKey]*deskResult[calendar.Event]{key: {items: prior, loading: true, attempt: start}, different: {items: prior, attempt: start}}
	d.projectAcceptedMove(scope, e, start.Add(time.Hour), e.End.Add(90*time.Minute), true)
	r := m.entries[key]
	if !r.invalidated || !r.attempt.IsZero() || len(r.items) != 3 || !r.items[0].Start.Equal(start.Add(time.Hour)) || !r.items[1].End.Equal(other.End.Add(90*time.Minute)) || r.items[0].RemoteVersion != "" || r.items[2].RemoteVersion != "before" {
		t.Fatal("missing or unsafe projection")
	}
	if prior[0].RemoteVersion != "before" || m.entries[different].attempt.IsZero() {
		t.Fatal("modified shared or unrelated calendar")
	}
}
