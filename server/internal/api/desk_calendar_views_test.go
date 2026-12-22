package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskPeriodMenu(t *testing.T) {
	s, st := testServer(t)
	read := func(target string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(target, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Tabs) != 5 || len(d.Components[0].Children) != 3 || d.Components[0].Style != "calendar-nav" {
			t.Fatalf("нет общей навигации %s", target)
		}
		return d
	}
	for _, v := range []struct {
		id         string
		n          int
		prev, next string
	}{
		{"day", 1, "2026-01-03", "2026-01-05"},
		{"work", 5, "2025-12-22", "2026-01-05"},
		{"seven", 7, "2025-12-22", "2026-01-05"},
		{"month", 0, "2025-12-01", "2026-02-01"},
		{"year", 0, "2025-01-01", "2027-01-01"},
	} {
		prefix := "calendar:" + v.id + "~"
		d := read(prefix + "2026-01-04")
		nav := d.Components[0]
		grid := d.Components[len(d.Components)-1]
		if nav.Actions[0].Target != prefix+v.prev || nav.Actions[2].Target != prefix+v.next || d.ActiveTab != prefix+"2026-01-04" {
			t.Fatal(v, nav.Actions, d.ActiveTab)
		}
		if v.n > 0 && (len(grid.Columns) != v.n || len(grid.Children) != v.n) {
			t.Fatal(v, grid.Columns)
		}
		for _, tab := range d.Tabs {
			if strings.HasPrefix(tab.ID, "calendar:three") {
				t.Fatal("устаревший вид", tab)
			}
		}
	}
	if d := read("calendar:three~2026-01-04"); d.ActiveTab != "calendar:day~2026-01-04" || len(d.Components[1].Columns) != 1 {
		t.Fatal("не сохранилась дата", d.ActiveTab)
	}
	if err := st.SetSetting(deskWeekdaysKey, "true"); err != nil {
		t.Fatal(err)
	}
	if d := read("calendar:week"); d.ActiveTab != "calendar:work" || len(d.Components[1].Columns) != 5 {
		t.Fatal("не применена настройка")
	}
	if d := read("calendar:seven"); len(d.Components[1].Columns) != 7 {
		t.Fatal("нельзя выбрать всю неделю")
	}
	req := actionRequest{desk: true, Action: "desk_save_colors", Target: "calendar:three~2026-01-04", Params: map[string]string{"purple": " Архитектура "}}
	back, err := s.execute(req)
	if err != nil || back != req.Target {
		t.Fatal(back, err)
	}
	if got := read(back).Components[0].Props[4]; got.Value != "Архитектура" || got.Label != "purple" {
		t.Fatal(got)
	}
	settings, err := s.buildScreenForPhone("calendar:colors~"+back, "", "", 0, false, false, deskLayout)
	if err != nil || settings.Components[1].Fields[4].Value != "Архитектура" {
		t.Fatal("подпись не восстановлена", err)
	}
	req.Params["red"] = strings.Repeat("ё", 49)
	if _, err = s.execute(req); err == nil {
		t.Fatal("длинное название")
	}
	req.desk = false
	req.Params = nil
	if _, err = s.execute(req); err == nil {
		t.Fatal("действие вне Desk")
	}
}

func TestDeskMeetingMaterials(t *testing.T) {
	s, st := testServer(t)
	var reads, downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		q := string(raw)
		switch {
		case strings.Contains(q, "<m:GetItem>") && strings.Contains(q, `Id="meeting-remote"`):
			reads.Add(1)
			fmt.Fprint(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><Items><CalendarItem><ItemId Id="meeting-remote"/><Body BodyType="HTML"><![CDATA[<a href="https://docs.example.org/plan?a=1&amp;b=2">План встречи</a><a href="file:///tmp/test">Файл</a><a href="javascript:bad()">X</a>]]></Body><Attachments><FileAttachment><AttachmentId Id="actual-file"/><Name>План.pdf</Name><Size>3</Size></FileAttachment><ItemAttachment/><FileAttachment><AttachmentId Id="image"/><IsInline>true</IsInline></FileAttachment></Attachments></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`)
		case strings.Contains(q, "<m:GetAttachment>") && strings.Contains(q, `Id="actual-file"`):
			downloads.Add(1)
			fmt.Fprint(w, `<Envelope><Body><GetAttachmentResponse><ResponseMessages><GetAttachmentResponseMessage ResponseClass="Success"><Attachments><FileAttachment><AttachmentId Id="actual-file"/><Content>cGRm</Content></FileAttachment></Attachments></GetAttachmentResponseMessage></ResponseMessages></GetAttachmentResponse></Body></Envelope>`)
		default:
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	acc := &store.Account{Name: "Тест", Email: "a@example.org", Kind: store.AccountKindEWS, EWSURL: srv.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: "a@example.org", Password: "dummy"}
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	k := deskMailboxKey(acc.Name, s.eng.DeskMailConfigs()[acc.Name])
	event := calendar.Event{ID: "ews-local", RemoteID: "meeting-remote", RemoteVersion: "version-1", Calendar: "ews:" + acc.Name, Start: time.Now(), End: time.Now().Add(time.Hour), Place: "Зал https://meet.example.org/session/slot?q=1"}
	seed := func() {
		c := &s.deskData.meetings
		c.mu.Lock()
		c.entries = map[deskSourceKey]*deskResult[calendar.Event]{k: {loaded: time.Now(), items: []calendar.Event{event}}}
		c.mu.Unlock()
	}
	seed()
	var doc Document
	until := time.Now().Add(4 * time.Second)
	var path string
	for time.Now().Before(until) && path == "" {
		doc = Document{}
		s.deskAppointment(&doc, event.ID)
		for _, c := range doc.Components {
			if c.Style == "mail-parts" {
				if len(c.Children) != 1 || c.Children[0].Subtitle != "План.pdf" {
					t.Fatal("смешаны вложения")
				}
				path = c.Children[0].Actions[0].Target
			}
		}
		if path == "" {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if path == "" || reads.Load() != 1 || downloads.Load() != 0 || strings.Contains(path, "actual-file") {
		t.Fatalf("загрузка: %q, %d/%d", path, reads.Load(), downloads.Load())
	}
	if doc.Components[1].Meta != "Зал meet.example.org" || doc.Components[2].Actions[0].Target != "https://meet.example.org/session/slot?q=1" || doc.Components[3].Actions[0].Target != "https://docs.example.org/plan?a=1&b=2" || doc.Components[4].Style != "mail-parts" {
		t.Fatal("ссылки встречи")
	}
	token := path[strings.LastIndex(path, "/")+1:]
	if _, _, ok := s.meetingFile(event.ID, "wrong"); ok {
		t.Fatal("неверный токен")
	}
	rec := httptest.NewRecorder()
	s.handleMeetingFile(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	if name, data, ok := s.meetingFile(event.ID, token); !ok || name != "План.pdf" || string(data) != "pdf" {
		t.Fatal(name, ok)
	}
	event.RemoteVersion = "version-2"
	seed()
	if _, _, ok := s.meetingFile(event.ID, token); ok || downloads.Load() != 1 {
		t.Fatal("изменённая встреча")
	}
	for _, bad := range []string{"file:///data", "http://trusted.invalid@other.invalid/", "javascript:bad()", "https://", "https://abc.example/\nabc", "https://abc.example\\@bad.invalid"} {
		if _, ok := meetingWebURL(bad); ok {
			t.Fatal(bad)
		}
	}
}
