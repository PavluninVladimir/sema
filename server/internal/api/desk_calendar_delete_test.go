package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"strings"
	"testing"
	"time"
)

func TestDeskDeleteEvent(t *testing.T) {
	s, st := testServer(t)
	start := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	e := calendar.Event{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Calendar: "local", Title: "Test", Zone: "UTC", Start: start, End: start.Add(time.Hour)}
	if err := st.SaveCalendarEvent(e); err != nil {
		t.Fatal(err)
	}
	e, err := st.CalendarEvent(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	const screen = "calendar:day~2026-12-24"
	doc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	items := doc.Components[0].Children[2].Children[0].Children
	if len(items) != 1 || items[0].ID != meetingStamp(e) || len(items[0].Actions) != 1 || len(items[0].Menu) != 1 || items[0].Actions[0].Target != "calendar:event~"+e.ID {
		t.Fatalf("unexpected agenda: %+v", items)
	}
	a := items[0].Menu[0]
	if a.Action != "desk_calendar_delete" || a.Target != e.ID || a.ConfirmOK == "" || a.Confirm == "" || a.Value != "personal" {
		t.Fatal(a)
	}
	p := map[string]string{"version": meetingStamp(e), "scope": "single", "mode": a.Value}
	req := actionRequest{desk: true, Action: a.Action, Target: a.Target, Screen: screen, Params: p, ctx: t.Context()}
	reject := func() {
		t.Helper()
		if _, err := s.deskRefresh(req); err == nil {
			t.Fatal("unexpected delete")
		}
		if _, err := st.CalendarEvent(e.ID); err != nil {
			t.Fatal(err)
		}
	}
	reject()
	p["confirmed"] = "true"
	req.desk = false
	reject()
	req.desk = true
	p["scope"] = "series"
	reject()
	p["scope"] = "single"
	p["version"] = "old"
	reject()
	p["version"] = meetingStamp(e)
	p["mode"] = "cancel"
	reject()
	p["mode"] = "personal"
	if screen, err := s.deskRefresh(req); err != nil || screen != req.Screen {
		t.Fatal(screen, err)
	}
	if _, err := st.CalendarEvent(e.ID); err == nil {
		t.Fatal("still present")
	}
}

func TestDeskDeletePermission(t *testing.T) {
	e := calendar.Event{ID: "ews-1", Calendar: "ews:a", RemoteID: "r", RemoteVersion: "v", ExchangeMeeting: true, InviteStatus: "Accept", RecurringID: "Occurrence", Start: time.Now()}
	allow := func(string) bool { return false }
	if _, ok := deskDeleteAction(e, func(string) bool { return true }, true); ok {
		t.Fatal("readonly")
	}
	a, ok := deskDeleteAction(e, allow, false)
	if !ok || a.Value != "guest" || !strings.Contains(a.Confirm, "только из вашего календаря") || !strings.Contains(a.Confirm, "повторение") {
		t.Fatal(a)
	}
	e.ExchangeOrganizer = true
	a, ok = deskDeleteAction(e, allow, false)
	if !ok || a.Value != "cancel" || !strings.Contains(a.Confirm, "отмену всем") {
		t.Fatal(a)
	}
	e = calendar.Event{ID: "g", Revision: 1, Calendar: "google:test", RemoteID: "r", RemoteVersion: "v", Attendees: []string{"a@example.org"}}
	if _, ok := deskDeleteAction(e, allow, false); ok {
		t.Fatal("readonly Google")
	}
	if a, ok := deskDeleteAction(e, allow, true); !ok || a.Value != "cancel" {
		t.Fatal(a)
	}
}
