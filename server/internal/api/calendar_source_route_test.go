package api

import (
	"errors"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestGoogleCalendarSourceRouteBlocksCachedProvider(t *testing.T) {
	s, st := testServer(t)
	const account = "проба"
	const owner = "owner@example.test"
	prefix := store.CalendarSettingsPrefix(account)
	if err := st.SaveMailConf(account, &store.MailConf{Auth: store.AuthGoogle, Host: "imap.gmail.com", Username: owner}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(prefix+"owner_email", owner); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecretSetting(prefix+google.CalendarRefreshKey, "test-fixture"); err != nil {
		t.Fatal(err)
	}
	f := &testCalendarProvider{col: calendar.Collection{ID: "test", Title: "Работа", Account: account, Writable: true}}
	s.calendarProviders = map[string]calendar.Provider{account: f}
	st.SetSourceDesk(true)
	setServer := func(kind string) {
		t.Helper()
		if err := st.SetSourceRoute(store.SourceRoute{Kind: kind, ID: account, Executor: "server", Mode: "query"}); err != nil {
			t.Fatal(err)
		}
	}
	setServer("mail")
	if provider, err := s.googleCalendar(account); err != nil || provider != f {
		t.Fatalf("почтовое назначение ограничило календарь: %v, %v", provider, err)
	}
	setServer("calendar")
	if provider, err := s.googleCalendar(account); !errors.Is(err, engine.ErrSourceAssignedElsewhere) || provider != nil {
		t.Fatalf("кэш провайдера остался доступен: %v, %v", provider, err)
	}
}
