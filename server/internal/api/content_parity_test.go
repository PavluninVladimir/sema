package api

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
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
	for _, want := range []string{"Новая страница", "Пока нет страниц", "Поиск по страницам", "Найти", `data-storable="0"`, `data-content-parity="wiki"`} {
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
func TestPWAIncomingAndDeskShareSelection(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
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
	id := deskLetterAddress(0, m.ID, "")
	desk, err := s.buildScreenForPhone(id, "", "", 50, false, false, deskLayout)
	if err != nil || desk.ActivePanel != id {
		t.Fatal("письмо в Desk", err)
	}
	r := serve(s, asBrowser("GET", "/ui?screen="+url.QueryEscape(id), "", session))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	html := r.Body.String()
	for _, want := range []string{`data-content-parity="mail"`, `class="letter-preview"`, `aria-current="page"`, "Ответить всем", "Переслать", "В календарь", "sandbox", "Сверка"} {
		if !strings.Contains(html, want) {
			t.Error("нет элемента", want)
		}
	}
	if strings.Contains(html, "blocked.example") || strings.Contains(html, "steal()") {
		t.Fatal("HTML попал в оболочку")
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
		{"/ui?screen=settings:system~monitor", "Мониторинг и обслуживание", "Долгие запросы"},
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
