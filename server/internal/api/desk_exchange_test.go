package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func demoExchange(t *testing.T, day time.Time) (*store.Account, *atomic.Int32, *atomic.Bool) {
	t.Helper()
	const login = "office@example.org"
	const password = "local-fixture"
	mail := ewstest.New(login, password)
	t.Cleanup(mail.Close)
	projects := mail.AddFolder("msgfolderroot", "Проекты")
	nested := mail.AddFolder(projects, "Договоры")
	mail.AddMessage(nested, ewstest.Message("folder@example.org", "client@example.org", login, "Документы по проекту", "Встречаемся в пятницу."), false, day)
	var calls atomic.Int32
	var denied atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if denied.Load() && bytes.Contains(raw, []byte("<m:GetItem>")) {
			fmt.Fprint(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Error"><MessageText>The request is invalid.</MessageText><ResponseCode>ErrorInvalidRequest</ResponseCode></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`)
			return
		}
		if !bytes.Contains(raw, []byte("<m:FindItem ")) {
			mail.Config.Handler.ServeHTTP(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != login || pass != password {
			w.WriteHeader(401)
			return
		}
		calls.Add(1)
		if denied.Load() {
			w.WriteHeader(403)
			return
		}
		if !bytes.Contains(raw, []byte("CalendarView")) || !bytes.Contains(raw, []byte(`Id="calendar"`)) {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `<Envelope><Body><FindItemResponse><ResponseMessages><FindItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="true"><Items>`)
		for _, v := range []struct {
			id, title string
			at        int
			cancel    bool
		}{{"one", "Совещание отдела", 11, false}, {"two", "Вечерний созвон", 21, false}, {"cancel", "Отменённая встреча", 14, true}} {
			at := day.Add(time.Duration(v.at) * time.Hour)
			fmt.Fprintf(w, `<CalendarItem><ItemId Id="%s"/><Subject>%s</Subject><Start>%s</Start><End>%s</End><Location>Переговорная 3</Location><IsCancelled>%t</IsCancelled></CalendarItem>`, v.id, v.title, at.UTC().Format(time.RFC3339), at.Add(time.Hour).UTC().Format(time.RFC3339), v.cancel)
		}
		fmt.Fprintf(w, `<CalendarItem><ItemId Id="all"/><Subject>День проекта</Subject><IsAllDayEvent>true</IsAllDayEvent><Start>%s</Start><End>%s</End></CalendarItem>`, day.UTC().Format(time.RFC3339), day.AddDate(0, 0, 1).UTC().Format(time.RFC3339))
		fmt.Fprint(w, `</Items></RootFolder></FindItemResponseMessage></ResponseMessages></FindItemResponse></Body></Envelope>`)
	}))
	t.Cleanup(endpoint.Close)
	return &store.Account{Name: "Проект", Email: login, Kind: store.AccountKindEWS, EWSURL: endpoint.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: password}, &calls, &denied
}

func TestDeskExchangeCalendarAndFolders(t *testing.T) {
	s, st := testServer(t)
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	acc, calls, denied := demoExchange(t, day)
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	s.calendarNow = func() time.Time { return day }
	read := func(screen string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatalf("%s: %v", screen, err)
		}
		return d
	}
	wait := func(screen, needle string) *Document {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for {
			d := read(screen)
			raw, _ := json.Marshal(d)
			if strings.Contains(string(raw), needle) {
				return d
			}
			if time.Now().After(until) {
				t.Fatalf("%s: no %s / %s / %.1200s", screen, needle, d.Subheading, raw)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	if _, err := s.buildScreen("calendar", "", "", 0); err != nil || calls.Load() != 0 {
		t.Fatal("web must not fetch Exchange", err)
	}
	d := wait("calendar:day", "Вечерний созвон")
	grid := d.Components[len(d.Components)-1]
	if grid.Style != "calendar-hours" || len(grid.Children[0].Children) != 25 {
		t.Fatal("calendar with all-day event")
	}
	hours := grid.Children[0].Children
	if hours[0].Children[0].Title != "День проекта" || len(hours[15].Children) > 0 || hours[12].Children[0].Title != "Совещание отдела" {
		t.Fatal("wrong events")
	}
	if got := read(hours[22].Children[0].Actions[0].Target); got.Heading != "Вечерний созвон" || got.Components[1].Meta != "Переговорная 3" || !strings.Contains(got.Subheading, "только чтение") {
		t.Fatal("details", got.Heading)
	}
	read("calendar:day")
	if calls.Load() != 1 {
		t.Fatal("duplicate refresh", calls.Load())
	}
	denied.Store(true)
	if _, err := s.execute(actionRequest{Action: "desk_refresh_exchange", Screen: "calendar:day", desk: true}); err != nil {
		t.Fatal(err)
	}
	stale := wait("calendar:day", "не разрешил чтение")
	if !strings.Contains(stale.Subheading, "Данные на") {
		t.Fatal(stale.Subheading)
	}
	if _, err := s.execute(actionRequest{Action: "desk_refresh_exchange"}); err == nil {
		t.Fatal("accepted non-Desk action")
	}
	d = wait(deskFoldersPage, "Договоры")
	var folder string
	for _, sc := range d.Screens {
		if sc.ID != "inbox" {
			continue
		}
		for _, box := range sc.Children {
			if box.ID != "inbox@Проект" {
				continue
			}
			for _, f := range box.Children {
				if f.Title == "Проекты/Договоры" {
					folder = f.ID
				}
			}
		}
	}
	if folder == "" {
		t.Fatal("no nested folder in sidebar")
	}
	d = read(folder)
	failure := d.Components[len(d.Components)-1]
	if failure.Title != "Не удалось открыть папку" || !strings.Contains(failure.Caption, "Exchange отклонил запрос") ||
		strings.Contains(failure.Caption, "ErrorInvalidRequest") || len(failure.Actions) != 1 || failure.Actions[0].Target != folder {
		t.Fatalf("missing recovery: %+v", failure)
	}
	denied.Store(false)
	d = read(failure.Actions[0].Target)
	raw, _ := json.Marshal(d.Components)
	if !strings.Contains(string(raw), "Документы по проекту") || d.ActiveTab != folder {
		t.Fatalf("letter missing: %.950s", raw)
	}
	msg := read(d.Components[1].Actions[0].Target)
	if msg.ActiveTab != folder {
		t.Fatal("folder selection lost", msg.ActiveTab)
	}
	for _, c := range msg.Components {
		if c.Type == "text" && c.Style == "mail-body" && strings.TrimSpace(c.Text) == "Встречаемся в пятницу." {
			return
		}
	}
	t.Fatal("the native reader needs the message body in a text component")
}

func TestDeskWorkHours(t *testing.T) {
	s, _ := testServer(t)
	const target = "calendar:day~2026-12-21"
	save := actionRequest{desk: true, Action: "desk_save_hours", Target: target, Params: map[string]string{"hours_from": "08:30", "hours_to": "17:45"}}
	if got, err := s.execute(save); got != target || err != nil {
		t.Fatal(got, err)
	}
	for _, x := range []string{"08:29", "08:30", "27:10", "", "17:60"} {
		save.Params["hours_to"] = x
		if _, err := s.execute(save); err == nil {
			t.Fatal("bad span", x)
		}
	}
	if s.workHours() != "08:30-17:45" {
		t.Fatal("changed on error")
	}
	form, err := s.buildScreenForPhone("calendar:hours~"+target, "", "", 0, false, false, deskLayout)
	if err != nil || form.Components[1].Fields[0].Value != s.workHours() || form.Components[1].Submit.Target != target {
		t.Fatal("work hours", err)
	}
	d, err := s.buildScreenForPhone(target, "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Components[0].Actions) != 3 || d.ToolbarMenu[0].Target != "calendar:hours~"+target {
		t.Fatal("calendar menu or date navigation", d.ToolbarMenu)
	}
	grid := d.Components[len(d.Components)-1]
	if grid.Meta != "08:30-17:45" || len(grid.Children[0].Children) != 24 {
		t.Fatal("missing full day")
	}
	for _, h := range []int{0, 7, 18, 23} {
		if grid.Children[0].Children[h].Actions[0].Target != fmt.Sprintf("calendar:new~2026-12-21T%02d:00", h) {
			t.Fatal("off hours disabled", h)
		}
	}
}
