package api

import (
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWebDayAndProjectMaterials(t *testing.T) {
	s, st := testServer(t)
	seed := seedDeskWorkspace(t, st)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	opts := s.webViewerOpts(asBrowser("GET", "/ui", "", session))
	render := func(addr string) string {
		t.Helper()
		d, e := s.buildScreenForPhone(addr, "", "", 50, false, false, opts...)
		if e != nil {
			t.Fatal(e)
		}
		h, e := web.Render(toScreen(d))
		if e != nil {
			t.Fatal(e)
		}
		return string(h)
	}
	day := todayScreen + ":2031-02-05"
	h := render(day)
	for _, want := range []string{"day-week", "Рабочий", "Почтовый", "2031-02-04", "2031-02-12", "aria-current=\"date\"", "Следующая неделя"} {
		if !strings.Contains(h, want) {
			t.Errorf("день: нет %s", want)
		}
	}
	if !strings.Contains(render(seed.messageScreens[1]), "Связать с проектом") {
		t.Error("нельзя связать письмо")
	}
	if !strings.Contains(render("inbox"), "Письма без проекта") {
		t.Error("нет фильтра")
	}
	if err := st.CreatePersonalProject("mailtest", "Почтовый тест"); err != nil {
		t.Fatal(err)
	}
	m := &store.Message{MessageID: "web@test", Account: "test", Date: time.Now(), Subject: "Почтовый тест", Status: store.StatusInboxOK, Direction: "in"}
	if err := st.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(m.ID)
	page := mailClientScreen + "project~" + id
	if !strings.Contains(render(page), "desk_mail_link") {
		t.Error("нет формы")
	}
	for _, addr := range []string{day, page, mailClientScreen + "unlinked~0"} {
		if d, e := s.buildScreenForPhone(addr, "", "", 50, false, true, opts...); e == nil && d != nil && (d.MailProjects || d.ActivePanel == todayScreen || strings.Contains(string(mustJSONWebDay(d)), "Почтовый тест")) {
			t.Errorf("данные в снимке %s", addr)
		}
	}
	req := actionRequest{pwa: true, Action: "desk_mail_link", Screen: page, Target: id, Params: map[string]string{"project": "mailtest"}}
	if _, err := s.execute(req); err == nil {
		t.Error("доступ гостя")
	}
	req.owner = true
	redirect, err := s.execute(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(render(redirect), "desk_mail_unlink") {
		t.Error("нет привязки")
	}
}
func mustJSONWebDay(d *Document) []byte { b, _ := json.Marshal(d); return b }

func TestWebDayTimeline(t *testing.T) {
	event := func(role, clock, style string) Component {
		return Component{Role: role, Text: clock, Style: style, Title: clock, Actions: []Action{workGo("calendar:day", "Открыть")}}
	}
	rows := []Component{event("work", "Весь день", "all-day"), event("work", "08:30–10:00", ""), event("mail", "10:00–11:30", ""), event("work", "11:05:01", "signal"), event("mail", "23:40–24:00", "")}
	var v web.DayView
	dayTimeline(&v, Component{Meta: "09:00-17:00", Children: rows})
	if v.Conflict != nil || len(v.Hours) != 17 || v.Hours[0].Label != "Весь день" || v.Hours[1].Work[0].Meta != "26" || v.Hours[16].Mail[0].Text != "23:40–24:00" {
		t.Fatal(v)
	}
	v = web.DayView{}
	dayTimeline(&v, Component{Children: append(rows, event("work", "10:15–11:00", ""))})
	if v.Conflict == nil || v.Conflict.Title != "10:15–11:00" {
		t.Fatal(v.Conflict)
	}
}

func TestWebDayTransferConfirmation(t *testing.T) {
	s, st := testServer(t)
	seed := seedDeskWorkspace(t, st)
	d, e := s.buildScreenForPhone(todayScreen+":"+seed.day, "", "", 50, false, false, func(o *screenOptions) { o.pwa = true })
	if e != nil {
		t.Fatal(e)
	}
	screen := toScreen(d)
	html, e := web.Render(screen)
	if e != nil || !strings.Contains(string(html), "day-transfer") {
		t.Fatal("нет выбора проекта", e)
	}
	var event web.DayEvent
	for _, slot := range screen.Day.Hours {
		for _, row := range slot.Work {
			if row.ID == "demo-meeting-1" {
				event = row
			}
		}
	}
	if event.Stamp == "" {
		t.Fatal("нет версии")
	}
	req := actionRequest{Action: "desk_transfer_meeting", Screen: d.Screen, Target: event.Stamp, Params: map[string]string{"event": event.ID, "project": seed.project, "confirmed": "true"}, pwa: true}
	if _, err := s.execute(req); err == nil {
		t.Fatal("без прав")
	}
	params := url.Values{"action": {req.Action}, "screen": {d.Screen}, "target": {req.Target}, "event": {event.ID}, "project": {seed.project}, "confirmed": {"true"}}
	for _, prefetch := range []bool{true, false} {
		r := httptest.NewRequest("POST", "/do", strings.NewReader(params.Encode()))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		if prefetch {
			r.Header.Set("X-Sema-Prefetch", "1")
		}
		w := httptest.NewRecorder()
		s.handleWebDo(w, r)
		links, err := st.MeetingBindings()
		if err != nil {
			t.Fatal(err)
		}
		moved := links[store.MeetingKey{Source: "local", Event: event.ID}].Project == seed.project
		if prefetch && (moved || w.Code != 403) || !prefetch && (!moved || w.Code != 200) {
			t.Fatalf("prefetch=%v, status=%d, moved=%v", prefetch, w.Code, moved)
		}
	}
}
