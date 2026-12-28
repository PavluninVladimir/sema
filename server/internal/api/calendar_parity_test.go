package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWACalendarDayPlanIsExplicitAndLocal(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const date = "2026-12-27"
	const week = "calendar:seven~" + date
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return now }
	for id, title := range map[string]string{"chosen": "Показ проекта", "filtered": "Скрытая рядом встреча"} {
		check(st.SaveCalendarEvent(calendar.Event{Calendar: "local", ID: id, Title: title,
			Notes: "Записка не входит в план", Place: "Место не входит в план",
			Start: now, End: now.Add(time.Hour)}))
	}
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	check(err)
	var called atomic.Int32
	var redirect atomic.Bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			t.Error("Локальная модель перенаправила запрос")
			http.Error(w, "unexpected redirect", http.StatusBadRequest)
			return
		}
		called.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		body := string(raw)
		if r.Header.Get(llm.LocalModelOnlyHeader) != "1" || !strings.Contains(body, "Показ проекта") ||
			strings.Contains(body, "Скрытая рядом") || strings.Contains(body, "не входит в план") ||
			strings.Contains(body, "\"tools\"") {
			t.Error("План получил лишние данные либо вышел из локального режима")
		}
		if redirect.Load() {
			w.Header().Set("Location", "/other")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"План [1]"}}]}`)
	}))
	defer model.Close()
	check(s.eng.AddModel(engine.ModelConf{Type: "openai", BaseURL: model.URL + "/v1", Name: "local-plan", Model: "local-plan", Trusted: true}))
	check(s.eng.SetRoleField(engine.RoleChat, "model", "local-plan"))
	for _, mode := range []string{"day", "work", "seven", "month", "year"} {
		screen := "calendar:" + mode + "~" + date
		r := serve(s, asBrowser("GET", "/api/pwa/calendar?screen="+url.QueryEscape(screen), "", owner))
		var doc Document
		check(json.Unmarshal(r.Body.Bytes(), &doc))
		if r.Code != 200 || len(doc.ToolbarActions) < 2 || doc.ToolbarActions[len(doc.ToolbarActions)-1].Action != pwaCalendarPlanAction {
			t.Fatalf("Команда отсутствует на %s: %d", screen, r.Code)
		}
	}
	post := func(screen, events, token string, headers func(*http.Request)) *httptest.ResponseRecorder {
		raw, err := json.Marshal(actionRequest{Action: pwaCalendarPlanAction, Screen: screen, Target: date,
			Params: map[string]string{"events": events}})
		check(err)
		req := asBrowser("POST", "/api/pwa/calendar", string(raw), token)
		req.Header.Set("Content-Type", "application/json")
		if headers != nil {
			headers(req)
		}
		return serve(s, req)
	}
	const events = `["calendar:event~chosen","calendar:event~chosen","calendar:event~missing"]`
	for i, r := range []*httptest.ResponseRecorder{
		post(week, events, "", nil),
		post(week, events, owner, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }),
		post(week, events, owner, func(r *http.Request) { r.Header.Del("HX-Request") }),
	} {
		if want := []int{401, 403, 403}[i]; r.Code != want {
			t.Fatalf("Запрос без полномочий получил %d вместо %d", r.Code, want)
		}
	}
	if r := post("calendar:event~chosen", events, owner, nil); r.Code != 400 {
		t.Fatalf("План открыт на карточке: %d", r.Code)
	}
	if r := post(week, `["calendar:event~missing"]`, owner, nil); r.Code != 200 ||
		!strings.Contains(r.Body.String(), "нет загруженных встреч") || called.Load() != 0 {
		t.Fatalf("Пустой план запустил модель: %d %d", r.Code, called.Load())
	}
	r := post(week, events, owner, nil)
	var answer deskAnswer
	check(json.Unmarshal(r.Body.Bytes(), &answer))
	if r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" || answer.Text != "План [1]" ||
		len(answer.Sources) != 1 || answer.Sources[0].Target != "calendar:event~chosen" ||
		answer.Sources[0].Detail != "10:00–11:00" || called.Load() != 1 {
		t.Fatalf("Неверный план: %d %+v, вызовов модели %d", r.Code, answer, called.Load())
	}
	redirect.Store(true)
	r = post(week, events, owner, nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Локальная модель не ответила") || called.Load() != 2 {
		t.Fatalf("Редирект модели не прекратил вызов: %d %d", r.Code, called.Load())
	}
	check(s.eng.SetModelTrust("local-plan", false))
	r = post(week, events, owner, nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "назначьте роли") || called.Load() != 2 {
		t.Fatalf("Недоверенная модель получила запрос: %d %d", r.Code, called.Load())
	}
}

func TestPWACalendarUsesOwnerSessionAndCalendarActions(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return now }
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	check(err)
	request := func(method, path, body, session string) *http.Request {
		r := asBrowser(method, path, body, session)
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	const calendarURL = "/api/pwa/calendar?screen=calendar%3Aday~2026-12-27"
	if r := serve(s, request("GET", calendarURL, "", "")); r.Code == 200 {
		t.Fatal("Посторонний увидел календарь")
	}
	r := serve(s, request("GET", calendarURL, "", owner))
	var doc Document
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	check(json.Unmarshal(r.Body.Bytes(), &doc))
	found := map[string]bool{}
	for _, c := range doc.Components {
		found[c.Style] = true
	}
	if len(doc.Tabs) != 5 || !found["calendar-nav"] || !found["calendar-hours"] {
		t.Fatal("Нет календарной сетки Desk", found, doc.Tabs)
	}
	for i, action := range []string{"desk_save_hours", "desk_mail_sync", "calendar_save"} {
		raw, err := json.Marshal(actionRequest{Action: action, Screen: "calendar:day~2026-12-27",
			Target: "calendar:day~2026-12-27", Params: map[string]string{"hours_from": "10:00", "hours_to": "17:00"}})
		check(err)
		req := request("POST", "/api/pwa/calendar", string(raw), owner)
		if i == 2 {
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		if r := serve(s, req); r.Code != []int{200, 400, 403}[i] {
			t.Fatal(action, r.Code, r.Body.String())
		}
	}
	if got := st.Setting(deskHoursKey, ""); got != "10:00-17:00" {
		t.Fatalf("Рабочие часы не сохранились: %q", got)
	}
	const invalid = `{"action":"desk_save_hours","screen":"calendar:day~2026-12-27","target":"","params":{}}`
	if r := serve(s, request("POST", "/api/action", invalid, owner)); r.Code == 200 && !strings.Contains(r.Body.String(), "unknown action") {
		t.Fatal("Обычный API получил права календарной PWA")
	}
}

func TestPWAAgendaSharesOnlyOwnerProjection(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	check(err)
	a, revision, err := st.AgendaSettings()
	check(err)
	a.Visibility, a.Tasks = "busy", true
	check(st.SaveAgendaSettings(a, revision))
	const date = "2026-12-27"
	const regular = "/api/pwa/agenda?date=" + date + "&tz=UTC"
	const shared = regular + "&share=1"
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	check(st.SaveCalendarEvent(calendar.Event{Calendar: "local", ID: "FIXTURESECRET", Title: "Тема встречи",
		Notes: "Личная заметка", Place: "Место встречи", Start: start, End: start.Add(time.Hour)}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "test-task", Title: "Срок без времени", Due: date}))
	r := serve(s, asBrowser("GET", shared, "", owner))
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, disallowed := range []string{"revision", "calendars", "settings", "FIXTURESECRET", "Тема встречи", "Личная заметка", "Место встречи"} {
		if strings.Contains(r.Body.String(), disallowed) {
			t.Fatalf("Ушло поле %q: %s", disallowed, r.Body.String())
		}
	}
	if !strings.Contains(r.Body.String(), "Занято") || !strings.Contains(r.Body.String(), "Срок без времени") {
		t.Fatal(r.Body.String())
	}
	token, err := st.AddToken("Токен", []string{"all"})
	check(err)
	req := asBrowser("GET", regular, "", "")
	req.Header.Set("Authorization", "Bearer "+token)
	if r := serve(s, req); r.Code == 200 {
		t.Fatal("Bearer получил PWA-повестку")
	}
	_, revision, err = st.AgendaSettings()
	check(err)
	a.Mode = store.ProfileLocal
	raw, err := json.Marshal(agendaForm{Settings: a, Revision: revision})
	check(err)
	req = asBrowser("PUT", regular, string(raw), owner)
	req.Header.Set("Content-Type", "application/json")
	if r := serve(s, req); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	stale := asBrowser("PUT", regular, string(raw), owner)
	stale.Header.Set("Content-Type", "application/json")
	if r := serve(s, stale); r.Code != 409 {
		t.Fatal("Устаревшая команда принята", r.Code)
	}
	if r := serve(s, asBrowser("GET", shared, "", owner)); r.Code != 403 {
		t.Fatal("Локальная политика не блокирует выдачу другому окну", r.Code)
	}
	if r := serve(s, asBrowser("GET", regular, "", owner)); r.Code != 200 {
		t.Fatal("Локальная повестка владельца недоступна", r.Code)
	}
	if r := serve(s, asBrowser("GET", strings.Replace(regular, "/pwa/", "/desk/", 1), "", owner)); r.Code != 403 {
		t.Fatal("Сессия PWA получила прямой доступ к Desk", r.Code)
	}
}

func TestPWACalendarWithoutDeskCredentialsUsesLocalAuthPolicy(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	if r := doRequest(s, "GET", "/api/pwa/calendar", "", "127.0.0.1:8000", ""); r.Code == 200 {
		t.Fatal("Настройка локального доступа проигнорирована")
	}
}

func TestPWACalendarCreatesMovesAndDeletesWithVersion(t *testing.T) {
	s, st := testServer(t)
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	if err != nil {
		t.Fatal(err)
	}
	const date = "2026-12-27"
	const endpoint = "/api/pwa/calendar"
	const formScreen = "calendar:new~" + date + "T10:00"
	const dayScreen = "calendar:day~" + date
	r := serve(s, asBrowser("GET", endpoint+"?screen="+formScreen, "", owner))
	var doc Document
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &doc) != nil {
		t.Fatal(r.Code, r.Body.String())
	}
	var action *Action
	for _, part := range doc.Components {
		if part.ID == "calendar-event" {
			action = part.Submit
		}
	}
	if action == nil {
		t.Fatal("Нет редактора события")
	}
	send := func(req actionRequest, expect int) {
		t.Helper()
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		r := asBrowser("POST", endpoint, string(raw), owner)
		r.Header.Set("Content-Type", "application/json")
		if out := serve(s, r); out.Code != expect {
			t.Fatalf("Команда %s вернула %d вместо %d: %s", req.Action, out.Code, expect, out.Body.String())
		}
	}
	send(actionRequest{Action: action.Action, Target: action.Target, Screen: formScreen, Params: map[string]string{
		"title": "Встреча", "start_date": date, "end_date": date, "start_time": "10:00", "end_time": "11:00",
		"zone": "Europe/Samara",
	}}, 200)
	id, _, _ := strings.Cut(action.Target, ".")
	event, err := st.CalendarEvent(id)
	if err != nil || event.Title != "Встреча" {
		t.Fatal(event, err)
	}
	move := actionRequest{Action: "desk_calendar_move", Target: id, Screen: dayScreen, Params: map[string]string{
		"start": date + "T14:00", "end": date + "T15:00", "version": meetingStamp(event),
		"scope": "single", "confirmed": "true", "notify": "false",
	}}
	send(move, 200)
	send(move, 422)
	moved, err := st.CalendarEvent(id)
	if err != nil || moved.Revision != event.Revision+1 || moved.Start.In(time.Local).Format(time.TimeOnly) != "14:00:00" {
		t.Fatal(moved, err)
	}
	remove := actionRequest{Action: "desk_calendar_delete", Target: id, Screen: dayScreen, Params: map[string]string{
		"version": meetingStamp(moved), "scope": "single", "mode": "personal",
	}}
	send(remove, 422)
	remove.Params["confirmed"] = "true"
	send(remove, 200)
	if _, err := st.CalendarEvent(id); err == nil {
		t.Fatal("Удалённое событие осталось в календаре")
	}
}
