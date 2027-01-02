package api

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

func TestPWAOwnerWikiJourney(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	get := func(route string) string {
		t.Helper()
		r := serve(s, asBrowser("GET", "/ui?screen="+url.QueryEscape(route), "", session))
		if r.Code != 200 {
			t.Fatal(route, r.Code)
		}
		return r.Body.String()
	}
	for _, route := range []string{"inbox", "agenda", wikiScreen, personalScreen, "memory"} {
		body := get(route)
		if !strings.Contains(body, "Все пространства") || !strings.Contains(body, "Вики") {
			t.Errorf("неполное меню %s", route)
		}
	}
	body := get(wikiScreen)
	for _, want := range []string{"Новая страница", "Пока нет страниц", "Поиск по названию и тексту", "Найти", `data-storable="0"`, `data-content-parity="wiki"`} {
		if !strings.Contains(body, want) {
			t.Error("нужен элемент", want)
		}
	}
	screen := wikiScreen + ":new"
	target := regexp.MustCompile(`[A-Z2-7]{26}~0`).FindString(get(screen))
	if target == "" {
		t.Fatal("нет идентификатора на форме")
	}
	form := url.Values{"action": {"desk_wiki_save"}, "target": {target}, "screen": {screen}, "title": {"План"}, "body": {"<script>test(1)</script>"}}.Encode()
	for _, mode := range []string{"no-session", "no-hx", "foreign"} {
		req := asBrowser("POST", "/do", form, session)
		switch mode {
		case "no-session":
			req.Header.Del("Cookie")
		case "no-hx":
			req.Header.Del("HX-Request")
		case "foreign":
			req.Header.Set("Origin", "https://foreign.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		if r := serve(s, req); r.Code == 200 {
			t.Error("недопустимый запрос", mode)
		}
	}
	if pages, err := st.WikiPages("", ""); err != nil || len(pages) != 0 {
		t.Fatal("ранняя запись")
	}
	r := serve(s, asBrowser("POST", "/do", form, session))
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Изменить") || !strings.Contains(r.Body.String(), "&lt;script&gt;") {
		t.Fatal("страница не сохранена или не экранирована", r.Code)
	}
	if pages, err := st.WikiPages("", "План"); err != nil || len(pages) != 1 {
		t.Fatal("поиск страницы", err)
	}
	for _, suffix := range []string{"&snapshot=1", ""} {
		req := asBrowser("GET", "/ui?screen="+url.QueryEscape(wikiScreen)+suffix, "", session)
		if suffix == "" {
			req.Header.Set("X-Sema-Prefetch", "1")
		}
		if r := serve(s, req); strings.Contains(r.Body.String(), "План") {
			t.Fatal("снимок Вики")
		}
	}
	req := asBrowser("GET", "/api/ui?screen="+url.QueryEscape(wikiScreen), "", session)
	if r := serve(s, req); strings.Contains(r.Body.String(), "План") {
		t.Fatal("права HTML попали в общий JSON")
	}
}

func TestPWAMailStateUsesActualFolderFlagsAndReplyIdentifiers(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now()
	entries := []mail.FolderEntry{
		{Fetched: mail.Fetched{UID: 3, Subject: "Сверка", FromName: "Первый отправитель", MessageID: "<reply@example.test>", InReplyTo: []string{"<root@example.test>"}, Date: now}, Starred: true},
		{Fetched: mail.Fetched{UID: 2, Subject: "Сверка", FromName: "Второй отправитель", MessageID: "<unrelated@example.test>", Date: now.Add(-time.Hour)}, Seen: true},
		{Fetched: mail.Fetched{UID: 1, Subject: "Исходное", FromName: "Третий отправитель", MessageID: "<root@example.test>", Date: now.Add(-2 * time.Hour)}, Seen: true},
	}
	doc := &Document{pwaLive: true}
	s.deskFolderRows(doc, engine.MailPosition{Account: "проба", Folder: "INBOX"}, 7, entries)
	screen := toScreen(doc)
	a, b, c := screen.Panel[0], screen.Panel[1], screen.Panel[2]
	if !a.Unread || !a.Starred || b.Unread || b.Starred || c.Unread || c.Starred ||
		a.MailThread == "" || a.MailThread != c.MailThread || b.MailThread != "" {
		t.Fatal("статусы и связь должны происходить из заголовков и флагов папки")
	}
	html, err := web.Render(screen)
	if err != nil || strings.Count(string(html), "data-mail-thread=") != 2 || !strings.Contains(string(html), "data-mail-unread data-mail-starred") || strings.Contains(string(html), "root@example.test") {
		t.Fatal("неверная разметка флагов или наружу вышли заголовки цепочки", err)
	}
	doc.pwaLive = false
	for _, row := range toScreen(doc).Panel {
		if row.Unread || row.Starred || row.MailThread != "" {
			t.Fatal("неинтерактивная разметка получила свойства писем")
		}
	}
}
func TestPWAIncomingAndDeskShareSelection(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccounts([]*store.Account{{Name: "проба", Email: "reader@example.test", Host: "127.0.0.1", Port: 1}}); err != nil {
		t.Fatal(err)
	}
	const mid = "<letter@example.test>"
	err = st.InsertMessage(&store.Message{Account: "проба", MessageID: mid, UID: 11, FromAddr: "sender@example.test", FromName: "Тест", Subject: "Сверка", Snippet: "Проверка превью", Date: time.Now(), Status: store.StatusInboxOK, Direction: "in"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.MailboxMessage("проба", mid)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SaveBody(m.ID, store.Body{HTML: `<img src="https://blocked.example/pixel"><script>steal()</script>`, Text: "Пример"}); err != nil {
		t.Fatal(err)
	}
	st.IndexMessage(m.ID, m.Subject, m.FromAddr, "fixture")
	id := deskLetterAddress(0, m.ID, "")
	desk, err := s.buildScreenForPhone(id, "", "", 50, false, false, deskLayout)
	if err != nil || desk.ActivePanel != id {
		t.Fatal("письмо в приложении на Mac", err)
	}
	r := serve(s, asBrowser("GET", "/ui?screen="+url.QueryEscape(id), "", session))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	html := r.Body.String()
	for _, want := range []string{`data-content-parity="mail"`, `class="letter-preview library-unlinked">Без проекта · Проверка превью</span>`, `class="letter-time"`, `class="letter-heading"`, `data-sender-toggle`, `data-sender-key="`, `data-sender-email`, `aria-current="page"`, "Ответить всем", "Переслать", "В календарь", `sandbox="allow-popups allow-popups-to-escape-sandbox"`, `referrerpolicy="no-referrer"`, "Сверка"} {
		if !strings.Contains(html, want) {
			t.Error("нет элемента", want)
		}
	}
	if strings.Contains(html, "data-sender-exchange") || strings.Count(html, "data-sender-key=") != 1 {
		t.Error("Для IMAP нужна одна локальная карточка без обращения к справочнику")
	}
	if strings.Contains(html, "blocked.example") || strings.Contains(html, "steal()") {
		t.Fatal("HTML попал в оболочку")
	}
	for _, control := range []string{
		`class="desk-mail-context-compose"`, `class="mail-compose-list"`, `class="mail-compose-reader"`,
		`aria-keyshortcuts="C"`, `title="Написать (C)"`, `aria-label="Обновить"`,
		`data-mail-section="assist"`, `data-mail-section="day"`, `data-mail-folders`,
		`class="tabs-bar mail-folder-tabs"`, `href="#screen=ask" data-mail-context-link`, "Все папки",
	} {
		if !strings.Contains(html, control) {
			t.Errorf("нет почтовой команды %q", control)
		}
	}
	if strings.Contains(html, "/api/desk/") || strings.Contains(html, "desk_assist") || strings.Contains(html, "desk_refresh_mail") {
		t.Fatal("браузерная почта получила команду Desk")
	}
	query := url.QueryEscape("Сверка&fixture")
	r = serve(s, asBrowser("GET", "/ui?screen=inbox&search="+query, "", session))
	body := r.Body.String()
	panel, heading, ok := strings.Cut(body, `<section id="screen"`)
	if r.Code != 200 || !ok || !strings.Contains(panel, `class="letter-search"`) || strings.Count(body, `id="search"`) != 1 ||
		!strings.Contains(panel, `hx-get="/ui?screen=`+id+`&amp;search=`+query+`"`) || strings.Contains(heading, `id="search"`) {
		t.Fatalf("поиск в списке и переход с запросом: HTTP %d, экран %t, поле %t, полей %d, ссылки %q", r.Code, ok,
			strings.Contains(panel, `class="letter-search"`), strings.Count(body, `id="search"`),
			regexp.MustCompile(`hx-get="[^"]*received[^"]*"`).FindAllString(panel, -1))
	}
	mobile := asBrowser("GET", "/ui?screen=inbox&search=nonexistent-fixture", "", session)
	mobile.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile")
	r = serve(s, mobile)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `class="action panel-picker"`) || !strings.Contains(r.Body.String(), `data-content-clear`) {
		t.Fatal("на телефоне должна открываться очистка поиска даже без писем", r.Code)
	}
	refresh := asBrowser("POST", "/do", url.Values{"action": {"refresh"}, "screen": {id}}.Encode(), session)
	refresh.Header.Set(searchHeader, url.PathEscape("Сверка&fixture"))
	refresh.Header.Set(limitHeader, "25")
	r = serve(s, refresh)
	body = r.Body.String()
	if r.Code != 200 || !strings.Contains(body, `value="Сверка&amp;fixture"`) ||
		!strings.Contains(body, `data-limit="25"`) || !strings.Contains(body, `aria-current="page"`) {
		t.Fatalf("обновление потеряло применённый поиск, выбранное письмо или размер списка: HTTP %d", r.Code)
	}
}

func TestPWAMailDayUsesOwnerCalendarAndPersonalTasks(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return day }
	if err := st.SaveCalendarEvent(calendar.Event{Calendar: "local", ID: "MAIL-DAY", Title: "Проверка календаря",
		Start: day, End: day.Add(time.Hour), Zone: day.Location().String()}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePersonalTask(store.PersonalTask{ID: "demo-task-1", Title: "Проверка задач"}); err != nil {
		t.Fatal(err)
	}
	for _, projection := range []struct {
		path, style, target string
	}{
		{"/api/pwa/calendar?screen=calendar%3Aagenda~2026-12-28", "calendar-agenda", "calendar:event~MAIL-DAY"},
		{"/api/ui?screen=tasks%3Apersonal", "", "tasks:personal~edit:demo-task-1"},
	} {
		if r := serve(s, asBrowser("GET", projection.path, "", "")); r.Code == 200 {
			t.Errorf("экран без владельца: %s", projection.path)
		}
		r := serve(s, asBrowser("GET", projection.path, "", session))
		var doc Document
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &doc) != nil || len(doc.Components) == 0 {
			t.Fatalf("экран владельца %s: HTTP %d", projection.path, r.Code)
		}
		if doc.Components[0].Style != projection.style || !strings.Contains(r.Body.String(), projection.target) {
			t.Errorf("в выдаче %s нет ссылки %s", projection.path, projection.target)
		}
	}
}

func TestPWAOwnerMemoryAndHealth(t *testing.T) {
	s, _ := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ path, want, absent string }{
		{"/ui?screen=memory", "Граф", "Области и доступ"},
		{"/ui?screen=memory~areas", "Guardrails", ""},
		{"/ui?screen=settings:memory", "Разбор памяти", ""},
		{"/ui?screen=settings:memory~guardrails", "Guardrails", ""},
		{"/api/ui?screen=settings", "catalog-settings:memory", ""},
		{"/ui?screen=health", "Долгие запросы", "Мониторинг и обслуживание"},
		{"/ui?screen=settings:system", "Мониторинг и обслуживание", ""},
		// Владелец раскрывает историю на обоих экранах. Сводка за период
		// остаётся только на «Здоровье», в настройках нет её второй копии.
		{"/ui?screen=settings:system~monitor", "Мониторинг и обслуживание", "Время обработки на сервере за выбранный период"},
		{"/ui?screen=settings:system~monitor", "Долгие запросы", `id="sec-api-history"`},
	} {
		r := serve(s, asBrowser("GET", test.path, "", session))
		body := r.Body.String()
		if r.Code != 200 || !strings.Contains(body, test.want) || (test.absent != "" && strings.Contains(body, test.absent)) {
			t.Errorf("%s status %d want %q (%t) exclude %q", test.path, r.Code, test.want, strings.Contains(body, test.want), test.absent)
		}
	}
}

func TestPWAFileSearchUsesDeskQueryAndKeepsFilter(t *testing.T) {
	s, _ := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	r := serve(s, asBrowser("GET", "/ui?screen=files&filter=mail&search=fixture%26name", "", session))
	for _, part := range []string{"Поиск по файлам", "Найти", "Очистить поиск", "content-find", "filter=mail", "fixture%26name"} {
		if r.Code != 200 || !strings.Contains(r.Body.String(), part) {
			t.Errorf("статус %d, нет %q", r.Code, part)
		}
	}
}
