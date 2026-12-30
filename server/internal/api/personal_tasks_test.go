package api

import (
	"encoding/base64"
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestDailyCalendarSelection(t *testing.T) {
	s, _ := testServer(t)
	s.calendarNow = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local) }
	for address, date := range map[string]string{
		"calendar": "2026-12-16", "calendar:month": "2026-12-16", "calendar:week~2027-01-03": "2027-01-03", "calendar:month~2028-02-29": "2028-02-29",
	} {
		doc, err := s.buildScreenForPhone(address, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		if doc.ToolbarActions[0].Target != "calendar:new~"+date {
			t.Fatal(address, doc.ToolbarActions)
		}
		if len(doc.Tabs) != 5 || len(doc.Components[0].Actions) != 3 {
			t.Fatal(address, doc.Tabs)
		}
		for i, view := range []string{"day", "work", "seven", "month", "year"} {
			want := "calendar:" + view
			if strings.Contains(address, "~") {
				want += "~" + date
			}
			if doc.Tabs[i].ID != want {
				t.Fatal(address, doc.Tabs[i], want)
			}
		}
		target := "calendar:new~" + date
		if strings.Contains(address, "month") {
			target = "calendar:week~" + date
		}
		found := false
		for _, d := range doc.Components[1].Children {
			if d.ID == date && len(d.Actions) > 0 && d.Actions[0].Target == target {
				found = true
			}
		}
		if !found {
			t.Errorf("нет ссылки %s на %s", target, address)
		}
	}
}

func TestPersonalTaskUI(t *testing.T) {
	s, st := testServer(t)
	doc, err := s.buildScreen(personalScreen+"~new", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	req := actionRequest{Action: "personal_save", Target: doc.Components[1].Submit.Target, Params: map[string]string{"title": "  Позвонить  ", "due": "2026-12-17"}}
	if next, err := s.execute(req); err != nil || next != personalScreen {
		t.Fatal(next, err)
	}
	if _, err := s.execute(req); err != nil {
		t.Fatal(err)
	}
	rows, err := st.PersonalTasks(false)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	req.Target = personalTarget(rows[0])
	req.Action = "personal_finish"
	if _, err = s.execute(req); err != nil {
		t.Fatal(err)
	}
	if _, err = s.execute(req); err == nil {
		t.Fatal("устаревшая версия принята")
	}
	doc, err = s.buildScreen(personalScreen+"~done", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Components) != 1 || doc.Components[0].Children[0].Subtitle != "Позвонить" || doc.Storable {
		t.Fatal("неверный список выполненных дел или допустимое кэширование")
	}
	doc, err = s.buildScreen(personalScreen+"~edit:"+rows[0].ID, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.ToolbarMenu) == 0 || doc.ToolbarMenu[0].Confirm == "" || doc.ToolbarMenu[0].ConfirmOK != "Удалить" {
		t.Fatal("удаление без подтверждения")
	}
}

func TestPersonalTaskAccess(t *testing.T) {
	s, _ := testServer(t)
	r := httptest.NewRequest(http.MethodGet, "https://example.org/api/ui", nil)
	r.RemoteAddr = "203.0.113.1:5532"
	for _, page := range []string{personalScreen, personalScreen + "@project", personalScreen + "~done", personalScreen + "~new", personalScreen + "~edit:ABC^f:test"} {
		w := httptest.NewRecorder()
		if s.allowScreen(w, r, page) || w.Code != http.StatusForbidden {
			t.Fatal("открыт доступ к", page)
		}
	}
	for _, action := range []string{"personal_project", "personal_save", "personal_finish", "personal_reopen", "personal_delete"} {
		w := httptest.NewRecorder()
		if s.allowAction(w, r, actionRequest{Screen: "tasks", Action: action}) || w.Code != http.StatusForbidden {
			t.Fatal("разрешено", action)
		}
	}
}

func TestDailyWithoutModel(t *testing.T) {
	s, _ := testServer(t)
	if err := s.eng.RemoveProviderConnection(engine.GroupThisMachine); err != nil {
		t.Fatal(err)
	}
	if mail, model := s.eng.Configured(); !mail || model {
		t.Fatal(mail, model)
	}
	for _, addr := range []string{"health", notifyScreen, personalScreen, "calendar:day~2028-02-29", "calendar:year~2028-02-29"} {
		doc, err := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		if err != nil || doc.Active == "setup" || len(doc.Components) == 0 {
			t.Fatal(addr, err)
		}
		if addr == "health" && doc.Heading != "Здоровье" {
			t.Fatal(doc.Heading)
		}
		if strings.Contains(addr, ":year") {
			months := doc.Components[1].Children
			if len(months) != 12 || months[1].Children[len(months[1].Children)-1].ID != "2028-02-29" {
				t.Fatal("неверный февраль")
			}
			if doc.ToolbarActions[0].Target != "calendar:new~2028-02-29" {
				t.Fatal(doc.ToolbarActions)
			}
		}
	}
}

func TestDailyMailListSearchAndReply(t *testing.T) {
	s, st := testServer(t)
	if err := s.eng.RemoveProviderConnection(engine.GroupThisMachine); err != nil {
		t.Fatal(err)
	}
	raw := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("Обсуждаем переезд в пятницу. ", 6)))
	var id int64
	for i, entry := range []struct{ account, status, direction string }{
		{"проба", store.StatusInboxOK, "in"}, {"другой", store.StatusHam, "in"}, {"проба", store.StatusInboxOK, "out"}, {"проба", store.StatusServerTrash, "in"},
	} {
		m := &store.Message{MessageID: "test-" + strconv.Itoa(i), UID: uint32(i + 1), Account: entry.account, Status: entry.status, Direction: entry.direction, Subject: "Согласование переезда", FromAddr: "sender@example.org", Date: time.Now(), Snippet: raw}
		if err := st.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			id = m.ID
			if err := st.SaveBody(id, store.Body{Text: "Список мебели и адрес доставки"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	open := func(page, q string) *Document {
		d, err := s.buildScreenForPhone(page, "", q, 50, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(d)
		if strings.Contains(string(data), raw[:50]) || strings.Contains(string(data), "LLM") || d.Active == "setup" {
			t.Fatal("служебные данные вместо письма")
		}
		return d
	}
	d := open("inbox@проба", "переезда")
	if len(d.Panel) != 1 || d.ActivePanel != "" || d.Components[0].Style != "mail-empty" || !strings.Contains(d.Panel[0].Preview, "пятницу") {
		t.Fatalf("список %+v", d.Panel)
	}
	if other := open("inbox", ""); len(other.Panel) != 2 {
		t.Fatal(other.Panel)
	}
	if none := open("inbox", "абракадабра"); len(none.Panel) > 0 {
		t.Fatal(none.Panel)
	}
	r := open(d.Panel[0].ID, "мебели")
	if r.ActivePanel != d.Panel[0].ID || len(r.Components) < 4 || !strings.Contains(r.Components[3].Text, "доставки") {
		t.Fatal("чтение", r.Panel)
	}
	if bad := open(deskLetterAddress(0, id, "другой"), ""); bad.ActivePanel != "" {
		t.Fatal("письмо из другого ящика")
	}
	compose := open(r.Components[2].Actions[0].Target, "")
	data, _ := json.Marshal(compose.Components)
	if !strings.Contains(string(data), "sender@example.org") || !strings.Contains(string(data), "mail_draft_save") {
		t.Fatal("нет ручного ответа")
	}
	if a, err := st.MailDrafts(true, 10); err != nil || len(a) != 0 {
		t.Fatal("открытие ответа не должно отправлять письма")
	}
}

func TestDailyProjectAndStatus(t *testing.T) {
	s, st := testServer(t)
	open := func(addr string) *Document {
		d, err := s.buildScreenForPhone(addr, "", "", 50, false, false, deskLayout)
		if err != nil {
			t.Fatal(addr, err)
		}
		return d
	}
	form := open(personalScreen + "~project").Components[1]
	page, err := s.execute(actionRequest{Action: form.Submit.Action, Target: form.Submit.Target, Params: map[string]string{"name": "Новый офис"}})
	if err != nil {
		t.Fatal(err)
	}
	d := open(page)
	if len(d.Panel) != 5 || d.Panel[1].ID != "memory" || d.Panel[2].ID != todayScreen ||
		d.Panel[3].ID != page || d.Panel[3].Title != "Новый офис" {
		t.Fatal(d.Panel)
	}
	form = open(d.ToolbarActions[0].Target).Components[1]
	project := form.Fields[1].Value
	if project == "" {
		t.Fatal("не выбран проект")
	}
	next, err := s.execute(actionRequest{Action: form.Submit.Action, Target: form.Submit.Target, Params: map[string]string{"title": "Столы", "project": project, "status": "working"}})
	if err != nil || next != page {
		t.Fatal(next, err)
	}
	working := open(personalScreen + "~working@" + project)
	if working.Components[0].Children[0].Subtitle != "Столы" {
		t.Fatal("нет задачи")
	}
	tasks, _ := st.PersonalTasks(false)
	if len(tasks) != 1 || tasks[0].Project != project || !tasks[0].Started {
		t.Fatal(tasks)
	}
	tasks[0].Project = "missing"
	if st.SavePersonalTask(tasks[0]) == nil {
		t.Fatal("несуществующий проект")
	}
}

func TestDailyHours(t *testing.T) {
	s, _ := testServer(t)
	from := time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local)
	day := from.Format(time.DateOnly)
	begin := from.Add(9*time.Hour + 30*time.Minute)
	items := []calendar.Event{
		{ID: "a", AllDay: true, StartDate: day, EndDate: "2026-12-24"},
		{ID: "b", Start: begin, End: begin.Add(time.Hour)},
		{ID: "c", Start: begin, End: begin.Add(2 * time.Hour)},
		{ID: "d", Start: from.Add(23 * time.Hour), End: from.Add(25 * time.Hour)},
	}
	grid := calendarHours(from, from.AddDate(0, 0, 1), from, items, day)
	if len(grid.Children) != 1 || grid.Columns[0] != "Ср" {
		t.Fatal(grid.Columns)
	}
	hours := grid.Children[0].Children
	if len(hours) != 25 || hours[1].Text != "00:00" || hours[0].Text != "Весь день" || len(hours[0].Children) != 1 || hours[10].Text != "09:00" || len(hours[10].Children) != 2 || hours[len(hours)-1].Text != "23:00" {
		t.Fatal("неверная разбивка по часам")
	}
	if hours[10].Children[0].Text != "09:30–10:30" {
		t.Fatal(hours[10].Children[0].Text)
	}
	target := hours[11].Actions[0].Target
	if target != "calendar:new~2026-12-23T10:00" {
		t.Fatal(target)
	}
	ev, err := s.initialCalendarEvent("calendar:new", strings.TrimPrefix(target, "calendar:new~"))
	if err != nil || ev.Start.Hour() != 10 || ev.Start.Day() != 23 || ev.End.Sub(ev.Start) != time.Hour {
		t.Fatal(ev, err)
	}
	if _, err := s.initialCalendarEvent("calendar:new", "2026-12-23T25:00"); err == nil {
		t.Fatal("неверное время принято")
	}
}

func TestDailyAttachmentDraft(t *testing.T) {
	s, st := testServer(t)
	// Оформление доступно только клиенту с пропуском приложения.
	token := "sema_d_" + strings.Repeat("x7", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	d, err := s.buildScreenForPhone("mail-client:new", "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	var target, account string
	for _, c := range d.Components {
		if c.ID != "mail-editor" {
			continue
		}
		target = c.Submit.Target
		for _, f := range c.Fields {
			if f.Name == "account" {
				account = f.Value
			}
			if f.Type == "file" && f.Name != "desk_files" {
				t.Fatal(f.Name)
			}
		}
	}
	if target == "" || account == "" {
		t.Fatal("нет редактора")
	}
	const style = `{"runs":[{"start":0,"end":8,"mask":1}],"face":1,"size":14,"priority":1}`
	submit := func(name, format string) int {
		data, err := json.Marshal(map[string]any{
			"action": "mail_draft_save", "screen": "mail-client:new", "target": target,
			"params":    map[string]string{"to": "demo@example.org", "subject": "Встреча", "account": account, "body": "План", "format": format},
			"deskFiles": []store.MailDraftFile{{Name: name, Data: []byte("строка")}},
		})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/action", strings.NewReader(string(data)))
		r.RemoteAddr = "127.0.0.1:51312"
		r.Header.Set("Authorization", "Bearer "+token)
		if s.auth.Identify(r).Kind != "desk" {
			t.Fatal("не тестируем клиента Desk")
		}
		r.Header.Set("X-Sema-Layout", "desk")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleAction(w, r)
		if w.Code != 200 {
			t.Log(w.Body.String())
		}
		return w.Code
	}
	if submit("план.txt", `{"runs":[{"start":1,"end":8,"mask":1}]}`) == 200 {
		t.Fatal("Принято выделение с разрывом UTF-8")
	}
	if submit("имя\n.txt", style) == 200 {
		t.Fatal("недопустимое имя файла принято")
	}
	if code := submit("план.txt", style); code != 200 {
		t.Fatal(code)
	}
	id, _, _ := strings.Cut(target, ".")
	draft, err := st.MailDraft(id)
	if err != nil || draft.State != store.MailDraftEditing || len(draft.Content.Files) != 1 || string(draft.Content.Files[0].Data) != "строка" {
		t.Fatal(err, draft.State)
	}
	if draft.Content.Format != style {
		t.Fatal("не сохранилось оформление")
	}
	saved, err := s.buildScreenForPhone("mail-client:draft~"+id, "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range saved.Components {
		if c.ID == "mail-editor" {
			for _, f := range c.Fields {
				if f.Name == "format" && f.Value == style {
					return
				}
			}
		}
	}
	t.Fatal("при открытии черновика не вернулось оформление")
}

func TestDailyCalendarNavigation(t *testing.T) {
	s, _ := testServer(t)
	s.calendarNow = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local) }
	for part, dates := range map[string][3]string{
		"day":   {"2028-02-28", "2026-12-21", "2028-03-01"},
		"week":  {"2028-02-21", "2026-12-21", "2028-03-06"},
		"month": {"2028-01-01", "2026-12-21", "2028-03-01"},
		"year":  {"2027-01-01", "2026-12-21", "2029-01-01"},
	} {
		d, err := s.buildScreenForPhone("calendar:"+part+"~2028-02-29", "", "", 0, false, false, deskLayout)
		if err != nil || len(d.Components[0].Actions) != 3 {
			t.Fatal(part, err)
		}
		for i, nav := range d.Components[0].Actions {
			next, err := s.buildScreenForPhone(nav.Target, "", "", 0, false, false, deskLayout)
			if err != nil || next.ToolbarActions[0].Target != "calendar:new~"+dates[i] {
				t.Fatalf("%s, кнопка %d: %s (%v)", part, i, nav.Target, err)
			}
		}
	}
}

func TestDeskCommentKeepsCard(t *testing.T) {
	s, st := testServer(t)
	req := actionRequest{desk: true, Action: "personal_save", Target: "ABCD~0", Screen: personalScreen + "~new", Params: map[string]string{"title": "Выпуск", "comment": "Первый", "stay_on_task": "1"}}
	addr, err := s.personalActions(req)
	if err != nil || addr != taskAddr("ABCD") {
		t.Fatal(addr, err)
	}
	task, err := st.PersonalTask("ABCD")
	if err != nil {
		t.Fatal(err)
	}
	req.Screen = addr + "~today"
	req.Target = personalTarget(task)
	req.Params["comment"] = "Второй"
	addr, err = s.personalActions(req)
	if err != nil || addr != req.Screen {
		t.Fatal(addr, err)
	}
	task, err = st.PersonalTask("ABCD")
	if err != nil || strings.Count(task.Comments, "Первый") != 1 || strings.Count(task.Comments, "Второй") != 1 {
		t.Fatal(task.Comments, err)
	}
	req.Target = personalTarget(task)
	delete(req.Params, "stay_on_task")
	delete(req.Params, "comment")
	addr, err = s.personalActions(req)
	if err != nil || addr != todayScreen {
		t.Fatal(addr, err)
	}
}
