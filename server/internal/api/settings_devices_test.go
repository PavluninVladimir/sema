package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeviceSourceSettings(t *testing.T) {
	s, st := testServer(t)
	const account = "проба"
	conf := s.eng.MailConf(account)
	conf.Auth = store.AuthGoogle
	conf.Connected = "2026-12-29T12:00:00Z"
	if err := st.SaveMailConf(account, conf); err != nil {
		t.Fatal(err)
	}
	collection := calendar.Collection{Account: account, ID: "primary"}
	if err := st.SaveCalendarCollections(account, []calendar.Collection{collection}); err != nil {
		t.Fatal(err)
	}
	fullAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if err := st.ApplyCalendarChanges(collection.Key(), calendar.Changes{}, true, fullAt); err != nil {
		t.Fatal(err)
	}
	agent := &store.Agent{Name: "Рабочий компьютер", Fingerprint: "test-device", State: store.AgentOK}
	if err := st.SaveAgent(agent); err != nil {
		t.Fatal(err)
	}
	const device = "agent:test-device"

	submit := func(target string, params map[string]string) *actionRequest {
		return &actionRequest{Action: "save_source_route", Screen: devicesScreen, Target: target, owner: true, Params: params}
	}
	mail := submit("mail/"+account, map[string]string{"executor": device, "mode": "copy", "field.headers": "true"})
	if _, err := s.execute(*mail); err == nil {
		t.Fatal("смена загрузчика без подтверждения")
	}
	mail.Params["confirm_executor"] = "true"
	if page, err := s.execute(*mail); err != nil || page != devicesScreen {
		t.Fatalf("сохранение почты: %s %v", page, err)
	}
	cal := submit("calendar/"+account, map[string]string{"executor": "local", "mode": "copy", "calendar_copy": "busy"})
	if _, err := s.execute(*cal); err != nil {
		t.Fatal(err)
	}
	rMail, err := st.SourceRoute("mail", account)
	if err != nil || rMail.Executor != device || rMail.Mode != "copy" || !slices.Equal(rMail.Fields, []string{"headers"}) {
		t.Fatalf("почта: %+v %v", rMail, err)
	}
	rCal, err := st.SourceRoute("calendar", account)
	if err != nil || rCal.Executor != "local" || rCal.Mode != "copy" || !slices.Equal(rCal.Fields, []string{"busy"}) {
		t.Fatalf("календарь: %+v %v", rCal, err)
	}
	assertScreen := func(want ...string) {
		t.Helper()
		doc, err := s.buildScreen(devicesScreen, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, label := range want {
			if !strings.Contains(string(data), label) {
				t.Errorf("на экране нет %q", label)
			}
		}
	}
	assertScreen("Устройства и синхронизация", "Рабочий компьютер", "Ожидает загрузки", "Запрос без хранения",
		"Только интервалы занятости", "Последняя полная загрузка календаря", "Последний успешный вход")
	mail.Params["mode"] = "query"
	if _, err := s.execute(*mail); err != nil {
		t.Fatal(err)
	}
	rMail, err = st.SourceRoute("mail", account)
	if err != nil || rMail.Mode != "query" || len(rMail.Fields) != 0 {
		t.Fatalf("режим без хранения: %+v %v", rMail, err)
	}
	agent.State = store.AgentRevoked
	if err := st.SaveAgent(agent); err != nil {
		t.Fatal(err)
	}
	assertScreen("Назначенное устройство недоступно")
}

func TestDeviceSourceSettingsRejectInvalidRequests(t *testing.T) {
	s, st := testServer(t)
	guest, err := st.AddToken("Просмотр экранов", []string{"ui"})
	if err != nil {
		t.Fatal(err)
	}
	req := actionRequest{Action: "save_source_route", Target: "mail/проба", Params: map[string]string{
		"executor": "local", "mode": "query",
	}}
	if _, err := s.execute(req); err == nil {
		t.Fatal("запись без прав хозяина")
	}
	req.owner = true
	for _, target := range []string{"calendar/проба", "mail/проба@пример.рф", "task/1", "unknown", "mail/unknown"} {
		req.Target = target
		if _, err := s.execute(req); err == nil {
			t.Errorf("запись в неизвестный источник %q", target)
		}
	}
	req.Target = "mail/проба"
	req.Params["executor"] = "agent:nonexistent"
	req.Params["confirm_executor"] = "true"
	if _, err := s.execute(req); err == nil {
		t.Fatal("назначение неизвестного устройства")
	}
	for i, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/ui?screen=settings%3Adevices", ""},
		{http.MethodPost, "/api/action", `{"action":"save_source_route","target":"mail/проба","params":{"executor":"local","mode":"query"}}`},
	} {
		got := doRequest(s, tc.method, tc.path, tc.body, "192.0.2.5:8080", guest)
		if got.Code != http.StatusForbidden {
			t.Errorf("гостевой запрос %d: %d", i, got.Code)
		}
	}
}

func TestDeviceSourceSettingsWeb(t *testing.T) {
	s, st := testServer(t)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := fromBrowser(method, path, body, "", true)
		req.RemoteAddr = "127.0.0.1:8080"
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	page := call(http.MethodGet, "/ui?screen="+url.QueryEscape(devicesScreen), "")
	for _, want := range []string{"Устройства и синхронизация", "Подтверждаю смену загрузчика", "save_source_route|mail/проба"} {
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), want) {
			t.Fatalf("веб-форма: код %d, нет %q", page.Code, want)
		}
	}
	params := url.Values{
		"screen": {devicesScreen}, "_кнопка": {"save_source_route|mail/проба"},
		"executor": {"local"}, "mode": {"copy"}, "field.body": {"true"},
	}
	got := call(http.MethodPost, "/do", params.Encode())
	if got.Code != http.StatusOK {
		t.Fatalf("сохранение веб-формы: код %d, %s", got.Code, got.Body.String())
	}
	r, err := st.SourceRoute("mail", "проба")
	if err != nil || r.Mode != "copy" || !slices.Equal(r.Fields, []string{"body"}) {
		t.Fatalf("веб-форма не сохранилась: %+v %v", r, err)
	}
}
