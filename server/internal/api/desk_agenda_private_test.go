package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskPrivateAgenda(t *testing.T) {
	s, st := testServer(t)
	token := "sema_d_" + strings.Repeat("x1", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	const path = "/api/desk/agenda?date=2026-12-27&tz=Europe%2FSamara"
	const peer = "127.0.0.1:8000"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC)
	event := calendar.Event{ID: "PRIVATE-ID", Calendar: "local", Title: "Бюджет", Notes: "PRIVATE", Place: "PRIVATE", Attendees: []string{"PRIVATE"}, Start: start, End: start.Add(time.Hour)}
	check(st.SaveCalendarEvent(event))
	check(st.SavePersonalTask(store.PersonalTask{ID: "t", Title: "Отчёт", Due: "2026-12-27"}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "other", Title: "PRIVATE", Due: "2026-12-28"}))
	for _, v := range []struct{ origin, key string }{{peer, ""}, {"198.51.100.10:1234", token}} {
		r := doRequest(s, "GET", path, "", v.origin, v.key)
		if r.Code == 200 {
			t.Fatal("доступ без локального пропуска")
		}
	}
	read := func() agendaDay {
		t.Helper()
		r := doRequest(s, "GET", path, "", peer, token)
		if r.Code != 200 || strings.Contains(r.Body.String(), "PRIVATE") {
			t.Fatalf("%d: %s", r.Code, r.Body.String())
		}
		var d agendaDay
		check(json.Unmarshal(r.Body.Bytes(), &d))
		return d
	}
	write := func(form agendaForm, want int) {
		t.Helper()
		raw, err := json.Marshal(form)
		check(err)
		r := doRequest(s, "PUT", path, string(raw), peer, token)
		if r.Code != want {
			t.Fatalf("%d вместо %d: %s", r.Code, want, r.Body.String())
		}
	}
	d := read()
	if !d.Partial || len(d.Items) != 0 || d.Settings.Mode != "normal" {
		t.Fatal(d)
	}
	d.Settings.Mode = "hybrid"
	d.Settings.Visibility = "busy"
	write(d.agendaForm, 200)
	write(d.agendaForm, 409)
	d = read()
	if err := s.saveAgendaProfile(actionRequest{Target: d.Revision, Params: map[string]string{"mode": "normal"}}); err == nil {
		t.Fatal("режим Desk изменён извне через обычную форму")
	}
	log, err := st.SettingsLog("люди", 20)
	check(err)
	signed := false
	for _, row := range log {
		if row.Key == "agenda.preferences" && row.Who == "вы · Сёма на Mac" && !strings.Contains(row.After, "busy") {
			signed = true
		}
	}
	if !signed {
		t.Fatal("нет подписи Desk или в журнал попали настройки")
	}
	if len(d.Items) != 1 || d.Items[0].Title != "Занято" || d.Items[0].Start != "2026-12-27T01:00:00+04:00" || d.Partial {
		t.Fatal(d)
	}
	d.Settings.Tasks = true
	d.Settings.Visibility = "details"
	write(d.agendaForm, 200)
	d = read()
	if len(d.Items) != 2 || d.Items[0].Title != "Бюджет" || d.Items[1].Title != "Отчёт" || d.Items[1].Busy {
		t.Fatal(d)
	}
	d.Settings.Visibility = "hidden"
	write(d.agendaForm, 200)
	d = read()
	if !d.Partial || len(d.Items) != 1 || d.Items[0].Kind != "task" {
		t.Fatal(d)
	}
	for _, target := range []string{"local", "nope", "remote:forged"} {
		d.Settings.Routes = []agendaRoute{{From: "local", To: target}}
		write(d.agendaForm, 400)
	}
	if r := doRequest(s, "PUT", path, `{"settings":{},"settings":{}}`, peer, token); r.Code != 400 {
		t.Fatal(r.Code)
	}
}

type agendaLostAccess struct{ *testCalendarProvider }

func (agendaLostAccess) Pull(context.Context, calendar.Collection, string, time.Time) (calendar.Changes, error) {
	return calendar.Changes{}, errors.New("нет доступа")
}

func TestDeskAgendaAfterSync(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const account = "проба"
	check(st.SaveMailConf(account, &store.MailConf{Auth: store.AuthGoogle, Host: "imap.gmail.com", Username: "fixture@example.test"}))
	check(st.SetSetting(store.CalendarSettingsPrefix(account)+"owner_email", "fixture@example.test"))
	check(st.SetSecretSetting(store.CalendarSettingsPrefix(account)+google.CalendarRefreshKey, "fixture"))
	col := calendar.Collection{Account: account, ID: "01", Title: "Проект", Writable: true}
	check(st.SaveCalendarCollections(account, []calendar.Collection{col}))
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
	f := &testCalendarProvider{col: col, event: calendar.Event{Calendar: col.Key(), RemoteID: "evt", RemoteVersion: "1", Title: "Тема", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour)}}
	s.calendarProviders = map[string]calendar.Provider{account: f}
	a, rev, err := st.AgendaSettings()
	check(err)
	a.Visibility = "details"
	a.Routes = []agendaRoute{{From: col.Key(), To: "local"}}
	check(st.SaveAgendaSettings(a, rev))
	read := func() agendaDay {
		t.Helper()
		calendars, err := s.agendaCalendars()
		check(err)
		d := agendaDay{agendaForm: agendaForm{Settings: a}, Calendars: calendars}
		s.appendAgendaEvents(&d, start)
		return d
	}
	if day := read(); !day.Partial || len(day.Items) > 0 {
		t.Fatal(day)
	}
	s.pollAgendaGoogle(t.Context(), col.Key())
	s.deliverAgendaWork(t.Context())
	if n, err := st.AgendaPendingCount(); err != nil || n != 0 {
		t.Fatalf("ожидающие резервы %d %v", n, err)
	}
	if events, err := st.CalendarEvents(start, start.AddDate(0, 0, 1)); err != nil || len(events) != 2 {
		t.Fatalf("нет оригинала и резерва %+v %v", events, err)
	}
	if day := read(); day.Partial || len(day.Items) != 1 || day.Items[0].Title != "Тема" {
		t.Fatalf("ожидался только оригинал %+v", day)
	}
	f.event.RemoteVersion = "2"
	f.event.Start, f.event.End = start.Add(3*time.Hour), start.Add(4*time.Hour)
	s.pollAgendaGoogle(t.Context(), col.Key())
	if day := read(); len(day.Items) != 2 || day.Items[0].Start == day.Items[1].Start || day.Items[0].Technical == day.Items[1].Technical {
		t.Fatalf("старый резерв до завершения переноса должен быть видим %+v", day)
	}
	s.deliverAgendaWork(t.Context())
	if day := read(); len(day.Items) != 1 || day.Items[0].Technical {
		t.Fatalf("после подтверждения переноса нужен только оригинал %+v", day)
	}
	s.calendarProviders[account] = agendaLostAccess{f}
	s.pollAgendaGoogle(t.Context(), col.Key())
	if day := read(); !day.Partial || len(day.Items) != 1 || !day.Items[0].Technical || day.Items[0].Title != "Занято" {
		t.Fatalf("ожидался только резерв %+v", day)
	}
}

func TestAgendaRules(t *testing.T) {
	c := []agendaCalendar{{"local", "Свой", true}, {"google:abc:X", "Другой", true}, {"google:def:X", "Тот же", true}, {"remote:1", "Узел", true}, {"ews:2", "Чтение", false}}
	for _, routes := range [][]agendaRoute{
		{{From: "local", To: "google:abc:X"}, {From: "local", To: "google:def:X"}},
		{{From: "google:abc:X", To: "local"}, {From: "google:def:X", To: "local"}},
	} {
		if validAgendaRoutes(store.AgendaSettings{Visibility: "busy", Mode: "normal", Routes: routes}, c) {
			t.Fatal("один календарь подключён дважды", routes)
		}
	}
	for _, test := range []struct {
		mode, from, to string
		ok             bool
	}{
		{"normal", "local", "google:abc:X", true},
		{"normal", "google:abc:X", "google:def:X", false},
		{"local", "local", "google:abc:X", false},
		{"normal", "local", "remote:1", false},
		{"hybrid", "local", "remote:1", true},
		{"hybrid", "remote:1", "local", false},
		{"hybrid", "local", "ews:2", false},
	} {
		settings := store.AgendaSettings{Visibility: "busy", Mode: test.mode, Routes: []agendaRoute{{From: test.from, To: test.to}}}
		if validAgendaRoutes(settings, c) != test.ok {
			t.Fatal(test)
		}
	}
}
