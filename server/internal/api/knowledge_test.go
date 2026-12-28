package api

import (
	"context"
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mcp/mcptest"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeWebAndDesk(t *testing.T) {
	s, st := testServer(t)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(st.CreatePersonalProject("SIR", "Сириус 2.0"))
	get := func(screen string) *Document {
		t.Helper()
		d, e := s.buildScreenForPhone(screen, "", "", 0, false, false, func(o *screenOptions) { o.pwa = true })
		check(e)
		return d
	}
	post := func(screen string, a Action, p url.Values) string {
		t.Helper()
		p.Set("action", a.Action)
		p.Set("target", a.Target)
		p.Set("screen", screen)
		r := httptest.NewRequest("POST", "/do", strings.NewReader(p.Encode()))
		r.RemoteAddr = "127.0.0.1:1111"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		s.handleWebDo(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	page := wikiScreen + ":new@SIR"
	html := post(page, *get(page).Components[1].Submit, url.Values{"title": {"Комплект документов"}, "body": {"**Решение**\n\n- [ ] Проверить\n\n<script>bad()</script>"}, "project": {"SIR"}})
	if !strings.Contains(html, "<strong>Решение</strong>") || strings.Contains(html, "<script>bad") {
		t.Fatal("Markdown", html[max(0, len(html)-800):])
	}
	pages, e := st.WikiPages("SIR", "")
	check(e)
	id := pages[0].ID
	newTask := personalScreen + "~new:page:" + id + "@SIR"
	post(newTask, *get(newTask).Components[1].Submit, url.Values{"title": {"Собрать документы"}, "project": {"SIR"}, "checks": {"[x] Паспорт\nКопии\nФото"}})
	tasks, e := st.PersonalTasks(false)
	check(e)
	task := tasks[0]
	check(st.ConvertCheck(task.ID, task.Version, 1, "Я", ""))
	task, e = st.PersonalTask(task.ID)
	check(e)
	card := get(taskAddr(task.ID))
	raw, _ := json.Marshal(card.Components)
	for _, v := range []string{"Чек-лист · 1 из 2", "Подзадачи · 0 из 1", wikiAddr(id)} {
		if !strings.Contains(string(raw), v) {
			t.Fatal(v)
		}
	}
	board := hub + "board@SIR"
	for _, op := range []string{"knowledge_done", "personal_finish", "personal_save"} {
		if _, e = s.execute(actionRequest{Action: op, Screen: board, Target: personalTarget(task), Params: map[string]string{"title": task.Title, "status": "done", "project": "SIR"}}); e == nil {
			t.Fatal(op)
		}
	}
	html = post(board, workButton("Готово", "done", personalTarget(task)), url.Values{})
	if !strings.Contains(html, "Фото") || !strings.Contains(html, "data-work-column") || !strings.Contains(html, "knowledge_done") || !strings.Contains(html, "Открыть") || !strings.Contains(html, "Добавить") {
		t.Fatal("нет причины или доски", html[max(0, len(html)-1200):])
	}
	tasks, e = st.PersonalTasks(false)
	check(e)
	for _, child := range tasks {
		if child.Parent == task.ID {
			child.Done = true
			check(st.SavePersonalTask(child))
		}
	}
	task.Checks[1].Done = true
	check(st.SavePersonalTask(task))
	task.Version++
	post(board, workButton("Готово", "done", personalTarget(task)), url.Values{})
	for _, addr := range []string{wikiAddr(id), taskAddr(task.ID), hub + "summary@SIR", hub + "list@SIR", board} {
		d, e := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		check(e)
		b, _ := json.Marshal(d.Components)
		if !strings.Contains(string(b), "Готово") || d.Storable {
			t.Fatal(addr, string(b))
		}
	}
	for _, addr := range []string{wikiAddr(id), taskAddr(task.ID), hub + "access", board} {
		r := httptest.NewRequest("GET", "/ui?screen="+url.QueryEscape(addr), nil)
		r.RemoteAddr = "203.0.113.1:1234"
		w := httptest.NewRecorder()
		s.handleWebUI(w, r)
		if w.Code != 403 {
			t.Fatal(addr, w.Code)
		}
	}
}

func TestKnowledgeImport(t *testing.T) {
	s, st := testServer(t)
	srv := mcptest.New(t, false)
	srv.AuthRequired = false
	srv.ToolDefs = []mcptest.ToolDef{{Name: "wiki_get_page", Description: "Получить страницу"}}
	srv.CallReply = func(name string, args map[string]any) string {
		if args["id"] != "42" {
			t.Error(args)
		}
		return "Протокол встречи"
	}
	if e := st.SaveMCPServer(&store.MCPServer{Name: "wiki", URL: srv.URL(), Enabled: true}); e != nil {
		t.Fatal(e)
	}
	if e := s.eng.CheckMCP(context.Background(), "wiki"); e != nil {
		t.Fatal(e)
	}
	r := actionRequest{Action: "knowledge_import", owner: true, Params: map[string]string{"reader": workToken([]string{"wiki", "wiki_get_page"}), "source": "42", "title": "Протокол"}}
	if _, e := s.execute(r); e == nil || len(srv.Calls()) != 0 {
		t.Fatal("запрещённый вызов")
	}
	if e := st.SetMCPRules("wiki", map[string]string{"wiki_get_page": engine.PolicyAllow}, engine.PolicyDeny); e != nil {
		t.Fatal(e)
	}
	a, e := s.execute(r)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.execute(r)
	if e != nil || a != b {
		t.Fatal(a, b, e)
	}
	pages, e := st.WikiPages("", "Протокол встречи")
	if e != nil || len(pages) != 1 {
		t.Fatal(pages, e)
	}
}

func TestKnowledgeWorkspace(t *testing.T) {
	s, st := testServer(t)
	var raw string
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(st.InitWorkspaceOwner(func(v string) error { raw = v; return nil }))
	owner, _ := st.TokenByValue(raw)
	m, e := st.WorkspaceSelf(owner)
	check(e)
	join := func(account string) string {
		key, e := st.GrantWorkspace(owner, m.Workspace, store.WorkspaceGrant{Account: account, Role: workspace.Reviewer})
		check(e)
		return key
	}
	user := join("alex")
	agent := join("server-sema")
	check(st.SavePersonalTask(store.PersonalTask{ID: "T", Title: "Отчёт", Due: "2027-01-02", Details: "PRIVATE", Checks: []store.CheckItem{{Text: "Проверка"}}}))
	check(st.SaveWikiPage(store.WikiPage{ID: "W", Title: "Документ", Body: "PRIVATE"}))
	check(st.SaveWikiPage(store.WikiPage{ID: "B", Title: "Сосед", Body: "Сосед"}))
	offer := store.WorkOffer{Group: m.Workspace, Peers: []string{"account:alex"}, Until: time.Now().Unix() + 60, Materials: []store.WorkMaterial{{Kind: "date", ID: "T"}}}
	issue := func() {
		_, digest, e := st.PreviewWork(offer)
		check(e)
		check(st.ConfirmWork(offer, digest, offer.All))
	}
	issue()
	path := "/api/workspaces/v1/" + m.Workspace + "/work"
	read := func(key string, n int) string {
		t.Helper()
		w := doRequest(s, "GET", path, "", "127.0.0.1:1234", key)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		var rows []store.WorkView
		check(json.Unmarshal(w.Body.Bytes(), &rows))
		if len(rows) != n {
			t.Fatal(rows)
		}
		return w.Body.String()
	}
	if data := read(user, 1); strings.Contains(data, "PRIVATE") || strings.Contains(data, "Проверка") || !strings.Contains(data, "Отчёт") {
		t.Fatal(data)
	}
	read(agent, 0)
	for _, key := range []string{user, agent} {
		for _, addr := range []string{wikiAddr("W"), taskAddr("T"), hub + "list", "ask", "memory"} {
			if w := doRequest(s, "GET", "/api/ui?screen="+url.QueryEscape(addr), "", "127.0.0.1:1234", key); w.Code != 403 {
				t.Fatal(addr, w.Code)
			}
		}
		if w := doRequest(s, "POST", "/api/action", `{"action":"knowledge_done","target":"T~1","screen":"tasks:personal"}`, "127.0.0.1:1234", key); w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	offer.Peers = []string{"account:server-sema"}
	offer.Materials = []store.WorkMaterial{{Kind: "page", ID: "W"}}
	issue()
	if data := read(agent, 1); !strings.Contains(data, "PRIVATE") || strings.Contains(data, "Сосед") {
		t.Fatal(data)
	}
	check(st.SaveWikiPage(store.WikiPage{ID: "W", Version: 1, Title: "Изменено"}))
	read(agent, 0)
	check(st.SetWorkspaceBlocks(owner, m.Workspace, []workspace.Action{workspace.View}))
	if w := doRequest(s, "GET", path, "", "127.0.0.1:1234", user); w.Code != 403 {
		t.Fatal(w.Code)
	}
	check(st.SetWorkspaceBlocks(owner, m.Workspace, []workspace.Action{}))
	check(st.RevokeWorkspace(owner, m.Workspace, "alex"))
	read(join("alex"), 0)
	admin, e := st.AddToken("Команды", []string{"all"})
	check(e)
	w := doRequest(s, "POST", "/api/action", `{"action":"knowledge_done","target":"T~1","screen":"tasks:personal"}`, "127.0.0.1:1234", admin)
	if w.Code == 200 || !strings.Contains(w.Body.String(), "Проверка") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestKnowledgeCombinedFiltersAndCalendar(t *testing.T) {
	s, st := testServer(t)
	s.calendarNow = func() time.Time { return time.Date(2028, 2, 20, 12, 0, 0, 0, time.Local) }
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(st.CreatePersonalProject("SIR", "Сириус 2.0"))
	check(st.SaveWikiPage(store.WikiPage{ID: "W", Project: "SIR", Title: "Комплект документов"}))
	a := store.PersonalTask{ID: "A", Title: "Основная", Checks: []store.CheckItem{{Text: "Справка"}}, Priority: 3, Due: "2028-02-29", Project: "SIR", Assignee: "Анна"}
	check(st.SaveTaskLinked(a, "W"))
	a.ID = "B"
	a.Title = "Другая"
	a.Assignee = "Борис"
	check(st.SaveTaskLinked(a, "W"))
	addr, e := s.execute(actionRequest{Action: "knowledge_filters", Target: "list", Screen: hub + "list@SIR", Params: map[string]string{"who": "Анна", "q": "справка", "priority": "Высокий", "kind": "Задача", "wiki": "Есть", "status": "К выполнению", "month": "2028-02"}})
	check(e)
	for _, mode := range []string{"list", "board", "calendar"} {
		d, e := s.buildScreen(addr, "", "", 0)
		check(e)
		raw, e := json.Marshal(d.Components)
		check(e)
		if !strings.Contains(string(raw), "Основная") || strings.Contains(string(raw), "Другая") {
			t.Fatal(mode, string(raw))
		}
		if mode == "calendar" {
			if !strings.Contains(string(raw), "calendar-month") || !strings.Contains(string(raw), "2028-02-29") {
				t.Fatal("нет сетки")
			}
			break
		}
		next := "board"
		if mode == "board" {
			next = "calendar"
		}
		for _, tab := range d.Tabs {
			if strings.HasPrefix(tab.ID, hub+next+":") {
				addr = tab.ID
			}
		}
		if !strings.HasPrefix(addr, hub+next+":") {
			t.Fatal(d.Tabs)
		}
	}
}

func TestKnowledgeShareFormRoundTrip(t *testing.T) {
	s, st := testServer(t)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var raw string
	check(st.InitWorkspaceOwner(func(v string) error { raw = v; return nil }))
	owner, _ := st.TokenByValue(raw)
	m, e := st.WorkspaceSelf(owner)
	check(e)
	secret, e := st.GrantWorkspace(owner, m.Workspace, store.WorkspaceGrant{Account: "reader", Role: workspace.Member})
	check(e)
	reader, _ := st.TokenByValue(secret)
	check(st.CreatePersonalProject("SIR", "Сириус 2.0"))
	check(st.SavePersonalTask(store.PersonalTask{ID: "T", Title: "Показать", Due: "2029-01-03", Project: "SIR", Comments: "Скрыто"}))
	preview := actionRequest{Action: "knowledge_preview", owner: true, Target: "dates:SIR", Params: map[string]string{"group": m.Workspace, "until": "2099-12-30", "all": "true", "entire": "true"}}
	review, e := s.execute(preview)
	check(e)
	d, e := s.buildScreen(review, "", "", 0)
	check(e)
	b, _ := json.Marshal(d.Components)
	if !strings.Contains(string(b), "Показать") || !strings.Contains(string(b), "reader") || strings.Contains(string(b), "Скрыто") {
		t.Fatal(string(b))
	}
	confirm := d.Components[len(d.Components)-1].Submit
	req := actionRequest{Action: confirm.Action, Target: confirm.Target, Screen: review, owner: true, Params: map[string]string{"everyone": "true"}}
	_, e = s.execute(req)
	check(e)
	check(st.SavePersonalTask(store.PersonalTask{ID: "U", Title: "Вторая", Due: "2029-01-03", Project: "SIR"}))
	if _, e = s.execute(req); e == nil {
		t.Fatal("устаревший состав")
	}
	got, e := st.WorkspaceWork(reader, m.Workspace, true)
	check(e)
	if len(got) != 1 || got[0].Title != "Показать" {
		t.Fatal(got)
	}
	grants, e := st.WorkGrants()
	check(e)
	_, e = s.execute(actionRequest{Action: "knowledge_withdraw", Target: grants[0].ID, owner: true})
	check(e)
	got, e = st.WorkspaceWork(reader, m.Workspace, true)
	check(e)
	if len(got) != 0 {
		t.Fatal(got)
	}
}
