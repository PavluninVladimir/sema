package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
)

type agendaProviderFixture struct {
	testCalendarProvider
	afterRead func()
	calls     int
	writes    int
}

func (f *agendaProviderFixture) ApplyReservation(_ context.Context, _ calendar.Collection, e calendar.Event, _ calendar.ReservationState, _ bool, begin func(calendar.ReservationAttempt) error) (calendar.Event, error) {
	f.calls++
	if f.afterRead != nil {
		f.afterRead()
	}
	if err := begin(calendar.ReservationAttempt{Start: e.Start, End: e.End}); err != nil {
		return calendar.Event{}, err
	}
	f.writes++
	e.RemoteID, e.RemoteVersion = "fixture-reserve", "v1"
	return e, nil
}

func TestAgendaRevocationDuringCalendarRead(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const account = "проба"
	const owner = "owner@example.test"
	col := calendar.Collection{ID: "agenda-test", Account: account, Writable: true}
	check(st.SaveMailConf(account, &store.MailConf{Auth: store.AuthGoogle, Host: "imap.gmail.com", Username: owner}))
	check(st.SetSetting(store.CalendarSettingsPrefix(account)+"owner_email", owner))
	check(st.SetSecretSetting(store.CalendarSettingsPrefix(account)+google.CalendarRefreshKey, "fixture"))
	check(st.SaveCalendarCollections(account, []calendar.Collection{col}))
	a, rev, err := st.AgendaSettings()
	check(err)
	a.Routes = []agendaRoute{{From: "local", To: col.Key()}}
	check(st.SaveAgendaSettings(a, rev))
	f := &agendaProviderFixture{afterRead: func() {
		a, rev, err := st.AgendaSettings()
		check(err)
		a.Routes = nil
		check(st.SaveAgendaSettings(a, rev))
	}}
	s.calendarProviders = map[string]calendar.Provider{account: f}
	start := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	e := calendar.Event{ID: "evt", Calendar: "local", Start: start, End: start.Add(time.Hour)}
	check(st.SaveCalendarEvent(e, s.agendaSourceUpdate(e, false)...))
	s.deliverAgendaWork(t.Context())
	if f.calls != 1 || f.writes != 0 {
		t.Fatalf("чтений %d, записей после отзыва %d", f.calls, f.writes)
	}
}

func TestAgendaReservationReadOnlyGoogleSkipsWrite(t *testing.T) {
	s, st := testServer(t)
	account := "проба"
	mailbox := &store.MailConf{Auth: store.AuthGoogle, Host: "imap.gmail.com", Username: "owner@example.test", Mode: store.ModeReadOnly}
	col := calendar.Collection{ID: "agenda-test", Account: account, Writable: true}
	fixture := &agendaProviderFixture{}
	s.calendarProviders = map[string]calendar.Provider{account: fixture}
	if err := st.SaveMailConf(account, mailbox); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(store.CalendarSettingsPrefix(account)+"owner_email", mailbox.Username); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecretSetting(store.CalendarSettingsPrefix(account)+google.CalendarRefreshKey, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCalendarCollections(account, []calendar.Collection{col}); err != nil {
		t.Fatal(err)
	}
	if found, err := s.googleCalendarCollection(col.Key()); err != nil || !found.Writable || !s.eng.MailboxReadOnly(account) {
		t.Fatalf("фикстура не представляет записываемый календарь в ящике только для чтения: %+v, %v", found, err)
	}
	now := time.Now().Add(time.Hour)
	err := s.applyAgendaBlockLocked(t.Context(), store.AgendaWork{Source: "local", Target: col.Key(), Key: uuid.NewString(), Start: now, End: now.Add(time.Hour)})
	if err == nil || fixture.calls != 0 {
		t.Fatalf("календарь только для чтения получил запрос записи: %d, %v", fixture.calls, err)
	}
}

func TestAgendaReservationExistingInvitationAndRevokedRoute(t *testing.T) {
	s, st := testServer(t)
	source := calendar.Collection{Account: "fixture", ID: "external"}.Key()
	settings, revision, err := st.AgendaSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Routes = []store.AgendaRoute{{From: source, To: "local"}}
	if err := st.SaveAgendaSettings(settings, revision); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	original := calendar.Event{ID: "remote", Calendar: source, RemoteID: "remote", InviteUID: "fixture-uid", Start: now, End: now.Add(time.Hour)}
	alreadyLocal := original
	alreadyLocal.ID, alreadyLocal.Calendar, alreadyLocal.RemoteID = "existing-invitation", "local", ""
	if err := st.SaveCalendarEvent(alreadyLocal); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCalendarEvent(original, s.agendaSourceUpdate(original, false)...); err != nil {
		t.Fatal(err)
	}
	s.deliverAgendaWork(t.Context())
	events, err := st.CalendarEvents(now.Add(-time.Hour), now.Add(2*time.Hour))
	events = slices.DeleteFunc(events, func(e calendar.Event) bool { return e.Calendar != "local" })
	if err != nil || len(events) != 1 || events[0].ID != alreadyLocal.ID {
		t.Fatalf("резерв задублировал существующее приглашение: %v, %v", events, err)
	}
	if pending, err := st.AgendaPendingCount(); err != nil || pending != 0 {
		t.Fatal(pending, err)
	}
	original.Start = original.Start.Add(10 * time.Minute)
	original.Revision = 1
	if err := st.SaveCalendarEvent(original, s.agendaSourceUpdate(original, false)...); err != nil {
		t.Fatal(err)
	}
	settings, revision, err = st.AgendaSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Routes = nil
	if err := st.SaveAgendaSettings(settings, revision); err != nil {
		t.Fatal(err)
	}
	s.deliverAgendaWork(t.Context())
	events, err = st.CalendarEvents(now.Add(-time.Hour), now.Add(2*time.Hour))
	events = slices.DeleteFunc(events, func(e calendar.Event) bool { return e.Calendar != "local" })
	if err != nil || len(events) != 1 || events[0].ID != alreadyLocal.ID {
		t.Fatalf("запись после отзыва направления: %v, %v", events, err)
	}
}
