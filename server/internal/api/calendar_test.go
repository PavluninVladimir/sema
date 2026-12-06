package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type testCalendarProvider struct {
	col             calendar.Collection
	event           calendar.Event
	writes, removes int
}

func (f *testCalendarProvider) CalendarList(context.Context) ([]calendar.Collection, error) {
	return []calendar.Collection{f.col}, nil
}

func (f *testCalendarProvider) Pull(context.Context, calendar.Collection, string, time.Time) (calendar.Changes, error) {
	return calendar.Changes{Events: []calendar.Event{f.event}, Cursor: "cursor-test"}, nil
}

func (f *testCalendarProvider) Write(_ context.Context, col calendar.Collection, event calendar.Event, notify bool) (calendar.Event, error) {
	if !col.Writable {
		return calendar.Event{}, fmt.Errorf("read only")
	}
	if len(event.Attendees) > 0 && !notify {
		return calendar.Event{}, fmt.Errorf("missing invite confirmation")
	}
	f.writes++
	event.RemoteID, event.RemoteVersion = "remote-event", fmt.Sprintf("ver-%d", f.writes)
	f.event = event
	return event, nil
}

func (f *testCalendarProvider) Remove(_ context.Context, _ calendar.Collection, event calendar.Event, notify bool) error {
	if event.RemoteID != f.event.RemoteID || !notify {
		return fmt.Errorf("wrong cancellation")
	}
	f.removes++
	return nil
}

func TestCalendarWriteFromMailAndReconcile(t *testing.T) {
	s, st := testServer(t)
	account := "проба"
	if err := st.SaveMailConf(account, &store.MailConf{Auth: store.AuthGoogle, Host: "imap.gmail.com", Username: "owner@example.test"}); err != nil {
		t.Fatal(err)
	}
	f := &testCalendarProvider{col: calendar.Collection{ID: "test", Title: "Работа", Account: account, Writable: true}}
	s.calendarProviders = map[string]calendar.Provider{account: f}
	if err := st.SetSetting(store.CalendarSettingsPrefix(account)+"owner_email", "owner@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecretSetting(store.CalendarSettingsPrefix(account)+google.CalendarRefreshKey, "test-fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.calendarActions(actionRequest{Action: "calendar_google_list", Target: account, ctx: t.Context()}); err != nil {
		t.Fatal(err)
	}
	message := &store.Message{MessageID: "<calendar@example.test>", Subject: "Встреча из письма", Status: store.StatusInboxOK}
	if err := st.InsertMessage(message); err != nil {
		t.Fatal(err)
	}
	ics := []byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nSUMMARY:Детали\nUID:fixture-ics\nDTSTART:20261210T150000Z\nDTEND:20261210T160000Z\nEND:VEVENT\nEND:VCALENDAR")
	_, _, err := s.eng.AddFile(t.Context(), "invite.ics", "text/calendar", ics,
		engine.FileSource{Kind: store.SourceMail, Ref: itoa(message.ID)}, message)
	if err != nil {
		t.Fatal(err)
	}
	edit := fmt.Sprintf("calendar:from-mail~%d", message.ID)
	draft, err := s.initialCalendarEvent("calendar:from-mail", itoa(message.ID))
	if err != nil || draft.Start.UTC().Hour() != 15 || draft.InviteUID != "fixture-ics" {
		t.Fatalf("приглашение: %+v, %v", draft, err)
	}
	req := actionRequest{Action: "calendar_save", Target: draft.ID + ".0", Screen: edit, ctx: t.Context(),
		Params: map[string]string{"title": draft.Title, "collection": calendarChoiceName(f.col),
			"start_date": "2026-12-10", "end_date": "2026-12-10", "start_time": "15:00", "end_time": "16:00",
			"zone": "UTC", "attendees": "guest@example.test"}}
	if _, err := s.calendarActions(req); err == nil || f.writes != 0 {
		t.Fatalf("отправка приглашения без подтверждения: %d, %v", f.writes, err)
	}
	req.Params["notify"] = "true"
	for range 2 {
		if _, err := s.calendarActions(req); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := st.CalendarEvent(draft.ID)
	if err != nil || f.writes != 1 || saved.RemoteVersion != "ver-1" || saved.SourceMessage != message.ID {
		t.Fatalf("событие: %+v, %v, записей: %d", saved, err, f.writes)
	}
	f.event.Title, f.event.RemoteVersion = "Из Google", "remote-update"
	if _, err := s.calendarActions(actionRequest{Action: "calendar_google_sync", Target: f.col.Key(), ctx: t.Context()}); err != nil {
		t.Fatal(err)
	}
	saved, err = st.CalendarEvent(draft.ID)
	if err != nil || saved.Title != "Из Google" || saved.Revision != 2 {
		t.Fatalf("обновлённое событие: %+v, %v", saved, err)
	}
	reopen, err := s.initialCalendarEvent("calendar:from-mail", itoa(message.ID))
	if err != nil || reopen.ID != saved.ID {
		t.Fatalf("повтор приглашения: %+v, %v", reopen, err)
	}
	if _, err := s.calendarActions(actionRequest{Action: "calendar_delete", Target: saved.ID + ".2", ctx: t.Context()}); err != nil || f.removes != 1 {
		t.Fatalf("отмена события: %d, %v", f.removes, err)
	}
	if _, err := st.CalendarEvent(saved.ID); err == nil || !strings.Contains(err.Error(), "no rows") {
		t.Fatalf("отмена осталась в календаре: %v", err)
	}
}
