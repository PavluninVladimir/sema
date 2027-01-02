package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

type deskFixtureResponse struct {
	Body    []byte            `json:"body"`
	Headers map[string]string `json:"headers"`
}

func seedDeskMemoryGraph(t *testing.T, st *store.Store) []string {
	t.Helper()
	const workshop = "Подготовка"
	const demo = "Показ"
	for _, name := range []string{workshop, demo} {
		if err := st.SaveMemoryArea(&store.MemoryArea{Name: name, Title: name}); err != nil {
			t.Fatal(err)
		}
	}
	names := []struct{ label, area string }{
		{"Редактор", workshop}, {"«Орбита»", demo}, {"Сценарий показа", demo}, {"Заметки команды", workshop},
	}
	nodes := make([]int64, len(names))
	for i, name := range names {
		id, err := st.EnsureMemoryNode("сущность", name.label, name.area)
		if err != nil {
			t.Fatal(err)
		}
		nodes[i] = id
	}
	record, err := st.SaveMemory(&store.Memory{
		Kind: store.MemFact, Area: workshop, Agent: "Стенд",
		Text: "Редактор в вымышленном проекте «Орбита» проверяет сценарий показа и читает заметки команды.",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range []struct {
		from, to int
		relation string
	}{
		{0, 1, "участвует в"}, {0, 2, "проверяет"}, {0, 3, "читает"}, {2, 1, "описывает"},
	} {
		if err := st.AddMemoryEdge(nodes[edge.from], nodes[edge.to], edge.relation, record); err != nil {
			t.Fatal(err)
		}
	}
	targets := make([]string, len(nodes))
	for i, id := range nodes {
		targets[i] = "memory:node:" + strconv.FormatInt(id, 10)
	}
	return targets
}

type deskWorkspaceSeed struct {
	zone                                       *time.Location
	day, project                               string
	chat                                       int64
	memoryNodes, messageScreens, messageBodies []string
}

func seedDeskWorkspace(t *testing.T, st *store.Store) deskWorkspaceSeed {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	zone, err := time.LoadLocation("Europe/Samara")
	check(err)
	// Both views use a reserved domain and an unreachable loopback mailbox.
	check(st.SaveAccounts([]*store.Account{{Name: "проба", Email: "demo@example.test", Host: "127.0.0.1", Port: 1}}))
	now := time.Now().In(zone)
	day := now.Format(time.DateOnly)
	morning := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, zone)
	project := "orbita"
	check(st.CreatePersonalProject(project, "Орбита"))
	check(st.SavePersonalTask(store.PersonalTask{ID: "demo-task-1", Title: "Подготовить заметки к показу", Due: day, Project: project, Started: true}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "demo-task-2", Title: "Собрать вопросы команды", Due: morning.AddDate(0, 0, 1).Format(time.DateOnly), Project: project}))
	check(st.SavePersonalTask(store.PersonalTask{ID: "demo-task-3", Title: "Утвердить план встречи", Done: true}))
	check(st.SaveWikiPage(store.WikiPage{ID: "demo-wiki", Title: "План показа «Орбиты»", Body: "# План показа\n\n## Подготовка\n\n- Проверить сценарий\n- Собрать материалы\n- Назначить встречу\n\n> Все имена и записи на стенде вымышлены."}))
	check(st.SaveWikiPage(store.WikiPage{ID: "demo-wiki-notes", Title: "Заметки команды", Body: "## Решения\n\nСледующая встреча в 11:30.\n\n- Обновить список участников."}))
	memoryNodes := seedDeskMemoryGraph(t, st)
	chat, err := st.CreateChat("Подготовка показа")
	check(err)
	check(st.AddChatMsg(chat, "user", "Какие материалы взять на встречу?"))
	check(st.AddChatMsg(chat, "assistant", "Возьмите план показа, список вопросов и короткое описание сценария."))
	for i, title := range []string{"Запланирована демонстрация", "Проверьте заметки к встрече"} {
		_, err := st.PutNotification(&store.Notification{
			Key: fmt.Sprintf("fixture-notification-%d", i+1), Source: "core",
			Title: title, Summary: "Вымышленное уведомление проекта «Орбита».", Level: "warn",
			Ref: "calendar:event~demo-meeting-1", State: store.NotifyOpen,
		})
		check(err)
	}
	var messageScreens []string
	var messageBodies []string
	for i, subject := range []string{"Сверка даты демонстрации", "Материалы к встрече", "Вопросы для обсуждения"} {
		id := fmt.Sprintf("<fixture-%d@example.test>", i+1)
		snippet := "Добрый день! Сверим план показа и список участников. В начале встречи обсудим сценарий, затем оставим время для вопросов."
		check(st.InsertMessage(&store.Message{Account: "проба", MessageID: id, UID: uint32(i + 1), FromAddr: "anna@example.test", FromName: "Анна Образцова", To: "team@example.test", Subject: subject, Snippet: snippet, Date: now.Add(-time.Duration(i+1) * time.Hour), Status: store.StatusInboxOK, Direction: "in"}))
		message, err := st.MailboxMessage("проба", id)
		check(err)
		check(st.SaveBody(message.ID, store.Body{Text: snippet, HTML: "<p>" + snippet + "</p><p>До встречи, Анна</p>"}))
		messageScreens = append(messageScreens, "msg:"+strconv.FormatInt(message.ID, 10), deskLetterAddress(0, message.ID, ""))
		messageBodies = append(messageBodies, strconv.FormatInt(message.ID, 10))
	}
	for i, event := range []struct {
		title, place    string
		start, duration time.Duration
	}{
		{"Подготовка к показу", "Переговорная «Север»", time.Hour, 45 * time.Minute},
		{"Синхронизация по проекту «Орбита»", "Переговорная «Восток»", 150 * time.Minute, time.Hour},
		{"Встреча редакторов", "", 6 * time.Hour, 30 * time.Minute},
	} {
		start := morning.Add(event.start)
		var source int64
		if i == 1 {
			source, _ = strconv.ParseInt(messageBodies[0], 10, 64)
		}
		check(st.SaveCalendarEvent(calendar.Event{SourceMessage: source, ID: fmt.Sprintf("demo-meeting-%d", i+1), Calendar: "local", Zone: zone.String(), Title: event.title, Place: event.place, Notes: "Вымышленная встреча для проверки интерфейса.", Start: start, End: start.Add(event.duration)}))
	}
	check(st.SaveCalendarEvent(calendar.Event{ID: "demo-all-day", Calendar: "local", Zone: zone.String(), Title: "День проекта", AllDay: true, StartDate: day, EndDate: morning.AddDate(0, 0, 1).Format(time.DateOnly)}))
	a, revision, err := st.AgendaSettings()
	check(err)
	a.Mode, a.Visibility, a.Tasks = store.ProfileNormal, "details", true
	check(st.SaveAgendaSettings(a, revision))
	return deskWorkspaceSeed{zone: zone, day: day, project: project, chat: chat,
		memoryNodes: memoryNodes, messageScreens: messageScreens, messageBodies: messageBodies}
}

func TestDeskVisualFixtureExport(t *testing.T) {
	out := os.Getenv("SEMA_DESK_FIXTURE_OUT")
	if out == "" {
		t.Skip("set SEMA_DESK_FIXTURE_OUT to export synthetic pages")
	}
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	seed := seedDeskWorkspace(t, st)
	zone, day, project, chat := seed.zone, seed.day, seed.project, seed.chat
	memoryNodes, messageScreens, messageBodies := seed.memoryNodes, seed.messageScreens, seed.messageBodies
	if os.Getenv("SEMA_DESK_FIXTURE_NATIVE") == "1" {
		exportDeskSeed(t, st, filepath.Dir(out))
	}
	handler := s.Handler()
	owner, err := s.auth.OpenSession(1, "стенд", "127.0.0.1", "визуальная проверка")
	check(err)
	result := make(map[string]deskFixtureResponse)
	get := func(key, target string, phone bool) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765"+target, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Request-Type", "partial")
		req.Header.Set("X-Sema-TZ", zone.String())
		if phone {
			req.Header.Set("X-Sema-Phone", "1")
		}
		if key == "agenda-share" {
			req.AddCookie(&http.Cookie{Name: "sema_session", Value: owner})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Logf("%s -> %d %q", target, w.Code, strings.TrimSpace(w.Body.String()))
			return
		}
		headers := make(map[string]string)
		for _, name := range []string{"Content-Type", "Content-Security-Policy", "X-Content-Type-Options", "X-Sema-Build"} {
			if value := w.Header().Get(name); value != "" {
				headers[name] = value
			}
		}
		result[key] = deskFixtureResponse{Body: w.Body.Bytes(), Headers: headers}
	}
	for _, path := range web.Paths() {
		get(path, path, false)
	}
	for _, id := range messageBodies {
		raw := messagePath + "/" + id
		encoded := "/" + url.PathEscape(strings.TrimPrefix(messagePath, "/")) + "/" + id
		get(raw, encoded, false)
		result[encoded] = result[raw]
		result[strings.ToLower(encoded)] = result[raw]
	}
	extra := []string{todayScreen, todayScreen + ":" + day, mailClientScreen + "unlinked~0", "inbox@проба", "inbox~pending", "inbox~spam", "tasks:personal~wiki:view:demo-wiki-notes",
		"agenda", "tasks:personal~wiki", "tasks:personal~wiki:view:demo-wiki", "tasks:personal~wiki:edit:demo-wiki", "tasks:personal~wiki:edit:demo-wiki-notes", "settings:system~monitor", "settings:memory~guardrails", "tasks:personal~wiki:new", "tasks:personal~wiki:view:demo-wiki-notes", "tasks:personal~wiki@" + project,
		"tasks:personal", "tasks:personal~working", "tasks:personal~done", "tasks:personal@" + project, "tasks:personal~working@" + project,
		"tasks:personal~new", "tasks:personal~edit:demo-task-1@" + project, "tasks:personal~project",
		"chat:" + strconv.FormatInt(chat, 10), "mail-client:new", "mail-client:folders", "mail-client:drafts", "mail-client:sent", "senders", "settings:profile",
		entityAddr(mailScreen, "проба", "signatures"),
		"calendar", "calendar:day", "calendar:three", "calendar:week", "calendar:work", "calendar:seven",
		"calendar:month", "calendar:year", "calendar:agenda", "calendar:new", "calendar:new~" + day,
		"calendar:hours", "calendar:colors", "calendar:google", "calendar:event~demo-meeting-1", "calendar:event~demo-meeting-2",
	}
	extra = append(extra, memoryNodes...)
	screens := append(append(append([]string{}, coreScreens...), extra...), messageScreens...)
	for _, screen := range screens {
		for _, phone := range []bool{false, true} {
			prefix := "desk:"
			if phone {
				prefix = "phone:"
			}
			get(prefix+screen, "/ui?screen="+url.QueryEscape(screen), phone)
		}
		if pwaCalendarScreen(screen) {
			get("cal:"+screen, "/api/pwa/calendar?screen="+url.QueryEscape(screen), false)
		}
	}
	for _, target := range []struct{ screen, mark string }{
		{"settings:agents", "f:agent-listen-listen"}, {"settings:agents", "f:agent-off-notify-off_notify"},
		{"settings:models", "r:role-Чаты"}, {"settings:mail@проба~conn", "f:mailconn-проба-host"},
	} {
		addr := target.screen + "^" + target.mark
		for _, phone := range []bool{false, true} {
			prefix := "desk:"
			if phone {
				prefix = "phone:"
			}
			get(prefix+addr, "/ui?screen="+url.QueryEscape(addr), phone)
		}
	}
	for _, screen := range []string{"settings:agents", "settings:models", "settings:watch~chats"} {
		get("part:"+screen+":rare", "/ui?screen="+url.QueryEscape(screen)+"&part=rare", false)
	}
	for _, query := range []string{"", "модель", "уведом", "память", "агент", "почта", "календарь"} {
		// The production search index populates lazily. Snapshot the results only after its AJAX retries.
		for tries := 0; tries < 15; tries++ {
			get("settings:"+query, "/api/ui?screen=settings&search="+url.QueryEscape(query), false)
			if !strings.Contains(string(result["settings:"+query].Body), "index-building") {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	agenda := "/api/pwa/agenda?date=" + day + "&tz=" + url.QueryEscape(zone.String())
	get("agenda", agenda, false)
	get("agenda-share", agenda+"&share=1", false)
	get("mail-tasks", "/api/ui?screen=tasks%3Apersonal", false)
	// База этого теста одноразовая. Убираем вымышленный ящик после снимков рабочих экранов.
	check(st.SaveAccounts(nil))
	get("desk:setup", "/ui?screen=setup", false)
	get("phone:setup", "/ui?screen=setup", true)
	for _, id := range messageBodies {
		screen := "calendar:from-mail~" + id
		get("desk:"+screen, "/ui?screen="+url.QueryEscape(screen), false)
		get("cal:"+screen, "/api/pwa/calendar?screen="+url.QueryEscape(screen), false)
	}
	for _, key := range []string{"/", "/shell.css", "/desk_shell.css", "/calendar_parity.js", "desk:inbox", "phone:inbox", "desk:tasks:personal~wiki", "desk:agenda", "cal:calendar:day", "agenda", "agenda-share", "mail-tasks", "desk:setup", "settings:"} {
		if len(result[key].Body) == 0 {
			t.Errorf("fixture missing %q", key)
		}
	}
	for _, prefix := range []string{"desk:", "phone:"} {
		for _, target := range memoryNodes {
			if !strings.Contains(string(result[prefix+"memory:graph"].Body), `data-goto="`+target+`"`) {
				t.Errorf("%smemory:graph: отсутствует переход к %s", prefix, target)
			}
			if !strings.Contains(string(result[prefix+target].Body), "Узел · ") {
				t.Errorf("%s%s: отсутствует карточка узла", prefix, target)
			}
		}
	}
	if t.Failed() {
		return
	}
	raw, err := json.Marshal(result)
	check(err)
	check(os.MkdirAll(filepath.Dir(out), 0700))
	tmp, err := os.CreateTemp(filepath.Dir(out), ".desk-fixture-*")
	check(err)
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	check(tmp.Close())
	check(err)
	check(os.Rename(tmp.Name(), out))
	t.Logf("exported %d synthetic responses in %s, date %s", len(result), out, day)
}

func TestDeskVisualFixtureMemoryGraphNavigation(t *testing.T) {
	s, st := testServer(t)
	wantNode := seedDeskMemoryGraph(t, st)[0]
	load := func(screen string) *Document {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/ui?screen="+url.QueryEscape(screen), nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Sema-Layout", "desk")
		r := serve(s, req)
		if r.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", screen, r.Code, r.Body.String())
		}
		var doc Document
		if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
			t.Fatal(err)
		}
		return &doc
	}
	graph := findByID(load("memory:graph").Components, "memory-graph")
	if graph == nil || graph.Graph == nil || len(graph.Graph.Nodes) != 4 || len(graph.Graph.Edges) != 4 {
		t.Fatal("в GPUI не пришли синтетические узлы и связи")
	}
	for _, node := range graph.Graph.Nodes {
		if node.Label != "Редактор" {
			continue
		}
		if node.Target != wantNode {
			t.Fatalf("переход ведёт на %q, ожидается %q", node.Target, wantNode)
		}
		page := load(node.Target)
		for _, section := range page.Components {
			if section.Type == "section" && section.Title == "Узел · Редактор" {
				return
			}
		}
		t.Fatal("адрес узла не открывает его карточку")
	}
	t.Fatal("в графе нет узла «Редактор»")
}

// Snapshot the same synthetic workspace before issuing any PWA sessions.
// testServer opens local access to simplify HTTP tests. The native seed must
// have fresh-install access rules even if someone starts it outside Desk.
func exportDeskSeed(t *testing.T, st *store.Store, dir string) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.MkdirAll(dir, 0700))
	tmp, err := os.CreateTemp(dir, ".desk-seed-*")
	check(err)
	check(tmp.Close())
	defer os.Remove(tmp.Name())
	check(st.SnapshotTo(tmp.Name()))
	// Close the only writer before opening the finished, immutable file.
	func() {
		copyDB, err := store.Open(tmp.Name())
		check(err)
		defer func() { check(copyDB.Close()) }()
		check(copyDB.SetSetting(store.AuthLocalOpen.Key, "false"))
		check(copyDB.SetSetting(store.AuthLocalScope.Key, store.ScopeLoopback))
	}()
	u := &url.URL{Scheme: "file", Path: tmp.Name(), RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	check(err)
	defer db.Close()
	for _, table := range []string{"secrets", "sessions", "passkeys", "api_tokens", "agents", "work_queue", "workspace_devices"} {
		var count int
		check(db.QueryRow("SELECT count(*) FROM " + table).Scan(&count))
		if count != 0 {
			t.Fatalf("refusing to export native fixture with %d records in %s", count, table)
		}
	}
	check(os.Rename(tmp.Name(), filepath.Join(dir, "desk-seed.sqlite")))
}

func TestDeskSettingsCentreSyntheticHTTP(t *testing.T) {
	s, _ := testServer(t)
	const addr = "settings:watch~chats"
	const field = "nudge_max"
	const mark = "f:agent-listen-listen"
	call := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8765"+path, strings.NewReader(form.Encode()))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Request-Type", "partial")
		if method == http.MethodPost {
			req.Header.Set("X-Sema-Save", "1")
			req.Header.Set("HX-Current-Screen", url.QueryEscape(addr))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return serve(s, req)
	}
	anchor := call(http.MethodGet, "/ui?screen="+url.QueryEscape("settings:agents^"+mark), nil)
	if anchor.Code != 200 || !strings.Contains(anchor.Body.String(), "data-highlight=\""+mark+"\"") {
		t.Fatal("address failed to preserve the highlight marker", anchor.Code)
	}
	rare := call(http.MethodGet, "/ui?screen=settings%3Aagents&part=rare", nil)
	if rare.Code != 200 || !strings.Contains(rare.Body.String(), "data-hl=\""+mark+"\"") {
		t.Fatal("the target is absent from the settings page fragment", rare.Code)
	}
	findVersion := func(value string) string {
		t.Helper()
		w := call(http.MethodGet, "/ui?screen="+url.QueryEscape(addr), nil)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		doc, err := html.Parse(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		attr := func(node *html.Node, key string) string {
			for _, a := range node.Attr {
				if a.Key == key {
					return a.Val
				}
			}
			return ""
		}
		var find func(*html.Node) string
		find = func(node *html.Node) string {
			if node.Data == "input" && attr(node, "name") == field && attr(node, "value") == value {
				for current := node.Parent; current != nil; current = current.Parent {
					if v := attr(current, "data-revision"); v != "" {
						return v
					}
				}
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				if v := find(child); v != "" {
					return v
				}
			}
			return ""
		}
		version := find(doc)
		if version == "" {
			t.Fatal("numeric field revision missing")
		}
		return version
	}
	old := findVersion("3")
	save := func(version string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/do", url.Values{"screen": {addr}, "action": {"set_chat_settings"}, field: {"7"}, "_rev." + field: {version}})
	}
	if w := save(old); w.Code != 200 || !strings.Contains(w.Body.String(), `"ок":true`) {
		t.Fatal("save failed", w.Code, w.Body.String())
	}
	if got := findVersion("7"); got == old {
		t.Fatal("successful save returned the old HTML revision")
	}
	if w := save(old); w.Code != 409 {
		t.Fatal("stale revision accepted", w.Code)
	}
}
