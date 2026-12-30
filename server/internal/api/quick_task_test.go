package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestQuickTaskParsing(t *testing.T) {
	now := time.Date(2032, 12, 31, 16, 30, 30, 0, time.UTC)
	projects := []store.PersonalProject{{ID: "S", Name: "Сёма", Code: "SM"}, {ID: "A", Name: "Вторая команда", Code: "team"}}
	for _, tc := range []struct {
		screen, text, title, project, due, clock string
		priority                                 int
		tags                                     []string
	}{
		{personalScreen, "План на завтра в 17:20", "План", "", "2033-01-01", "17:20", 2, nil},
		{todayScreen, "Согласовать релиз завтра в 15:00 #Сёма !1", "Согласовать релиз", "S", "2033-01-01", "15:00", 3, nil},
		{todayScreen + ":2033-01-10", "Почитать", "Почитать", "", "2033-01-10", "", 2, nil},
		{personalScreen + "@A", "Договор #офис #ОФИС #доки/срочно p1", "Договор", "A", "", "", 3, []string{"офис", "доки/срочно"}},
		{personalScreen + "~working@S", "Созвон @\"Вторая команда\" 20:05:12 P3", "Созвон", "A", "2032-12-31", "20:05:12", 1, nil},
		{personalScreen, "Созвон в 9:05 @SM", "Созвон", "S", "2033-01-01", "09:05", 2, nil},
		{personalScreen, "Письмо a@example.org !важно 23.01.2033", "Письмо a@example.org !важно", "", "2033-01-23", "", 2, nil},
		{personalScreen, "Сдать 2033-02-19 08:00", "Сдать", "", "2033-02-19", "08:00", 2, nil},
		{hub + "list:" + workToken(map[string]string{"group": "Срок"}) + "@A", "Проверить #встреча", "Проверить", "A", "", "", 2, []string{"встреча"}},
	} {
		got, err := parseQuickTask(tc.screen, tc.text, projects, now)
		if err != nil || got.Screen != tc.screen || got.Title != tc.title || got.Priority != tc.priority || got.Project != tc.project || got.Due != tc.due || got.Time != tc.clock || !slices.Equal(got.Tags, tc.tags) {
			t.Errorf("%v => %+v %v", tc, got, err)
		}
	}
	for _, raw := range []string{"", "!1 #тег", "Договор @ошибка", "Проверить в 28:00", "Звонок сегодня в 13:00", "Отчёт 31.02.2033", "Звонок p3 !1", "План #Сёма @team", "Встреча сегодня завтра", "Звонок 15:00 17:00"} {
		if _, err := parseQuickTask(personalScreen, raw, projects, now); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, screen := range []string{"", "settings", personalScreen + "@XXX", todayScreen + ":bad", todayScreen + "@S", hub + "list:invalid", wikiScreen} {
		if _, err := parseQuickTask(screen, "Встреча", projects, now); err == nil {
			t.Errorf("accepted %q", screen)
		}
	}
	projects = append(projects, store.PersonalProject{ID: "B", Name: "СЁМА"})
	if _, err := parseQuickTask(personalScreen, "План #Сёма", projects, now); err == nil {
		t.Error("ambiguous project")
	}
}

func TestQuickTaskPreviewAndConfirm(t *testing.T) {
	s, st := testServer(t)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(st.CreatePersonalProject("S", "Сёма"))
	zone, e := time.LoadLocation("Europe/Samara")
	check(e)
	now := time.Now().In(zone).AddDate(1, 0, 0)
	s.calendarNow = func() time.Time { return now }
	owner, e := s.auth.OpenSession(1, "тест", "127.0.0.1", "quick")
	check(e)
	token := "sema_d_" + strings.Repeat("x1", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	_, e = auth.TakeDeskToken()
	check(e)
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	handler := s.Handler()
	submit := func(client string, req quickTaskRequest, want int) quickTask {
		t.Helper()
		data, _ := json.Marshal(req)
		r := httptest.NewRequest("POST", "http://127.0.0.1:8765/api/tasks/quick", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Sema-TZ", "Europe/Samara")
		r.RemoteAddr = "127.0.0.1:12345"
		if client == "desk" {
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("X-Sema-Layout", "desk")
		} else {
			r.AddCookie(&http.Cookie{Name: "sema_session", Value: owner})
			if client != "form" {
				r.Header.Set("HX-Request", "true")
			}
			if client == "foreign" {
				r.Header.Set("Sec-Fetch-Site", "cross-site")
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status=%d: %s", w.Code, w.Body.String())
		}
		var result quickTask
		if want == 200 {
			check(json.Unmarshal(w.Body.Bytes(), &result))
		}
		return result
	}
	req := quickTaskRequest{Screen: todayScreen, Text: "Согласовать релиз завтра в 15:00 #Сёма !1"}
	submit("foreign", req, 403)
	submit("form", req, 403)
	preview := submit("desk", req, 200)
	if preview.Saved || preview.Token == "" || preview.ProjectName != "Сёма" || preview.Zone != "Europe/Samara" {
		t.Fatal(preview)
	}
	if tasks, e := st.PersonalTasks(false); e != nil || len(tasks) != 0 {
		t.Fatal(tasks, e)
	}
	req.Token = preview.Token
	modified := req
	modified.Text += " срочно"
	submit("desk", modified, 409)
	modified = req
	modified.Screen = personalScreen
	submit("desk", modified, 409)
	now = now.AddDate(0, 0, 1)
	submit("desk", req, 409)
	now = now.AddDate(0, 0, -1)
	saved := submit("desk", req, 200)
	replay := submit("desk", req, 200)
	if !saved.Saved || saved.ID != preview.ID || saved.ID != replay.ID {
		t.Fatal(saved, replay)
	}
	tasks, e := st.PersonalTasks(false)
	check(e)
	day := now.AddDate(0, 0, 1)
	if len(tasks) != 1 || tasks[0].Title != "Согласовать релиз" || tasks[0].Priority != 3 || tasks[0].Due != day.Format(time.DateOnly) || tasks[0].Project != "S" {
		t.Fatal(tasks)
	}
	signals, e := st.PersonalSignals()
	check(e)
	values := signals[saved.ID]
	if len(values) != 1 || values[0].Mode != "system" || values[0].At != time.Date(day.Year(), day.Month(), day.Day(), 15, 0, 0, 0, zone).Unix() {
		t.Fatal(values)
	}
	req = quickTaskRequest{Screen: personalScreen + "~working@S", Text: "Дополнить план #бюджет P3"}
	req.Token = submit("web", req, 200).Token
	web := submit("web", req, 200)
	item, e := st.PersonalTask(web.ID)
	check(e)
	if !item.Started || item.Details != "#бюджет" || item.Priority != 1 || item.Project != "S" || item.Due != "" {
		t.Fatal(item)
	}
	for _, client := range []screenOpt{deskLayout, func(o *screenOptions) { o.pwa = true }} {
		doc, err := s.buildScreenForPhone(personalScreen, "", "", 0, false, false, client)
		check(err)
		labels := map[string]string{}
		for _, section := range doc.Components {
			for _, row := range section.Children {
				labels[row.Subtitle] = row.Meta
			}
		}
		if len(labels) != 2 || labels["Согласовать релиз"] != "Высокий приоритет" || labels["Дополнить план"] != "" {
			t.Fatal(labels)
		}
	}

}
