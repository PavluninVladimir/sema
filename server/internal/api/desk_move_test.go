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
