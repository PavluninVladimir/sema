package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"golang.org/x/net/html"
)

func TestPWAFoldersParity(t *testing.T) {
	s, st := testServer(t)
	const account = "Тестовый Exchange"
	const login = "folders@example.test"
	const password = "fixture-password"
	const nested = "Проекты/Договоры"
	const subject = "Договор из тестовой папки"
	const loading = "Обновляем папки…"

	office := ewstest.New(login, password)
	t.Cleanup(office.Close)
	parent := office.AddFolder("msgfolderroot", "Проекты")
	nestedID := office.AddFolder(parent, "Договоры")
	office.AddMessage(nestedID, ewstest.Message("fixture@example.test", "sender@example.test", login, subject, "Синтетическое письмо"), false, time.Now())
	started := make(chan struct{}, 4)
	answer := make(chan int)
	shutdown := make(chan struct{})
	var requests atomic.Int32
	var openingFolder, denyFolder atomic.Bool
	exchange := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "не удалось прочитать запрос", http.StatusBadRequest)
			return
		}
		listing := bytes.Contains(body, []byte("<m:FindFolder "))
		if listing && denyFolder.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if listing && !openingFolder.Load() {
			if requests.Add(1) > 2 {
				// Библиотека при отказе LIST со счётчиками пробует LIST без них.
				w.WriteHeader(http.StatusForbidden)
				return
			}
			select {
			case started <- struct{}{}:
			case <-shutdown:
				return
			}
			select {
			case status := <-answer:
				if status != http.StatusOK {
					w.WriteHeader(status)
					return
				}
			case <-r.Context().Done():
				return
			case <-shutdown:
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		office.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(exchange.Close)
	t.Cleanup(func() { close(shutdown) })
	if err := st.SaveAccounts([]*store.Account{{Name: account, Email: login, Kind: store.AccountKindEWS,
		EWSURL: exchange.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: password}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	owner, _ := makeSession(t, s, st)
	guest, err := st.AddToken("Гость", []string{"ui", "actions"})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.AddToken("Интеграция", []string{"all"})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	app := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Имитируем внешний запрос, сохраняя физическое соединение на петле.
		r.RemoteAddr = "203.0.113.5:4000"
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(app.Close)
	client := app.Client()
	client.Timeout = 5 * time.Second
	request := func(method, path, session, token string, form url.Values, headers map[string]string, want int) string {
		t.Helper()
		r, err := http.NewRequest(method, app.URL+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", app.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("HX-Request", "true")
		r.Header.Set(uiDictHeader, strconv.Itoa(UIDictVersion))
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("HX-Current-Screen", url.QueryEscape(deskFoldersPage))
		}
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "sema_session", Value: session})
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d вместо %d, %.300s", method, path, resp.StatusCode, want, body)
		}
		return string(body)
	}
	folders := "/ui?screen=" + url.QueryEscape(deskFoldersPage)
	post := url.Values{"action": {"refresh"}}
	request(http.MethodGet, folders, "", guest, nil, nil, http.StatusForbidden)
	request(http.MethodPost, "/do", "", guest, post, nil, http.StatusForbidden)
	request(http.MethodPost, "/do", "", admin, post, nil, http.StatusForbidden)
	request(http.MethodPost, "/do", owner, "", post, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden)
	request(http.MethodGet, folders, owner, "", nil, map[string]string{"X-Sema-Prefetch": "1"}, http.StatusNoContent)
	assertIdle := func(page string) {
		t.Helper()
		feed := pwaFolderFeed(t, page)
		if pwaFolderAttr(feed, "aria-busy") != "" || pwaFolderAttr(feed, "hx-trigger") != "" {
			t.Fatalf("#feed продолжает опрос: %v", feed.Attr)
		}
	}
	assertIdle(request(http.MethodGet, folders+"&snapshot=1", owner, "", nil, nil, http.StatusOK))
	assertIdle(request(http.MethodGet, folders, "", admin, nil, nil, http.StatusOK))
	inbox := request(http.MethodGet, "/ui?screen=inbox", owner, "", nil, nil, http.StatusOK)
	assertIdle(inbox)
	if !strings.Contains(inbox, `hx-get="`+folders+`"`) {
		t.Fatal("Почта не ведёт на общий экран папок")
	}
	assertIdle(request(http.MethodGet, "/ui?screen=files", owner, "", nil, nil, http.StatusOK))
	if requests.Load() != 0 {
		t.Fatal("запрос папок без перехода владельца на экран")
	}

	finishLoad := func(page string, status int) string {
		t.Helper()
		feed := pwaFolderFeed(t, page)
		path := pwaFolderAttr(feed, "hx-get")
		if path != folders || pwaFolderAttr(feed, "aria-busy") != "true" ||
			pwaFolderAttr(feed, "hx-trigger") != "load delay:2s" || pwaFolderAttr(feed, "hx-target") != "this" ||
			pwaFolderAttr(feed, "hx-swap") != "outerHTML" || pwaFolderAttr(feed, "hx-select") != "#feed" || !strings.Contains(page, loading) {
			t.Fatalf("нет отображения загрузки и адреса повторного запроса: %v", feed.Attr)
		}
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("обновление папок не дошло до Exchange")
		}
		assertIdle(request(http.MethodGet, "/ui?screen=files", owner, "", nil, nil, http.StatusOK))
		select {
		case answer <- status:
		case <-time.After(3 * time.Second):
			t.Fatal("Exchange не принял ответ теста")
		}
		for until := time.Now().Add(3 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
			page = request(http.MethodGet, path, owner, "", nil, nil, http.StatusOK)
			if pwaFolderAttr(pwaFolderFeed(t, page), "hx-trigger") == "" {
				assertIdle(page)
				if strings.Contains(page, loading) {
					t.Fatal("плашка загрузки осталась после снятия опроса")
				}
				return page
			}
		}
		t.Fatal("папки остались в состоянии загрузки после ответа Exchange")
		return ""
	}
	page := finishLoad(request(http.MethodGet, folders, owner, "", nil, nil, http.StatusOK), http.StatusOK)
	if !strings.Contains(page, "Обновить папки") || !strings.Contains(page, nested) || strings.Contains(page, "Почтовые ящики") {
		t.Fatal("PWA не показывает общий список Desk и его действие")
	}
	folderAddr := mailClientScreen + "folder~" + clientPosition(engine.MailPosition{Account: account, Folder: nested})
	if !strings.Contains(page, `hx-get="/ui?screen=`+url.QueryEscape(folderAddr)+`"`) {
		t.Fatalf("в PWA нет ссылки на папку %q", folderAddr)
	}
	raw := request(http.MethodGet, "/api"+folders, "", admin, nil, map[string]string{"X-Sema-Layout": "desk"}, http.StatusOK)
	var desk Document
	if err := json.Unmarshal([]byte(raw), &desk); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, group := range desk.Components {
		if group.Title == account {
			for _, row := range group.Children {
				found = found || row.Subtitle == nested && len(row.Actions) == 1 && row.Actions[0].Target == folderAddr
			}
		}
	}
	if desk.Heading != "Папки" || desk.ActiveTab != deskFoldersPage || !found || len(desk.ToolbarActions) != 1 ||
		desk.ToolbarActions[0].Action != "desk_refresh_folders" || desk.ToolbarActions[0].Label != "Обновить папки" {
		t.Fatal("Desk и PWA не совпадают по списку и действию")
	}
	if requests.Load() != 1 {
		t.Fatalf("Desk повторно запросил свежий список: %d обращений", requests.Load())
	}
	page = finishLoad(request(http.MethodPost, "/do", owner, "", post, nil, http.StatusOK), http.StatusForbidden)
	if !strings.Contains(page, nested) || !strings.Contains(page, "Показан предыдущий список.") ||
		!strings.Contains(page, "Не удалось обновить данные.") && !strings.Contains(page, "Exchange не разрешил чтение.") {
		t.Fatal("после ошибки пропал предыдущий список или отсутствует подсказка")
	}
	completed := requests.Load()
	assertIdle(request(http.MethodGet, folders, owner, "", nil, nil, http.StatusOK))
	assertIdle(request(http.MethodGet, "/ui?screen=files", owner, "", nil, nil, http.StatusOK))
	if requests.Load() != completed {
		t.Fatalf("после ответа Exchange появились новые запросы: %d → %d", completed, requests.Load())
	}

	t.Run("переход в папку и повтор после отказа", func(t *testing.T) {
		openingFolder.Store(true)
		denyFolder.Store(true)
		path := "/ui?screen=" + url.QueryEscape(folderAddr)
		request(http.MethodGet, path, "", guest, nil, nil, http.StatusForbidden)
		failure := request(http.MethodGet, path, owner, "", nil, nil, http.StatusOK)
		assertIdle(failure)
		crumb := pwaFolderTag(t, failure, "button", "class", "crumb")
		if pwaFolderAttr(crumb, "hx-get") != folders {
			t.Fatalf("крошка не ведёт на общий экран: %v", crumb.Attr)
		}
		if !strings.Contains(failure, "Не удалось открыть папку") || !strings.Contains(failure, ">Повторить</button>") {
			t.Fatal("ошибка папки без пояснения и кнопки повтора")
		}
		retry := pwaFolderTag(t, failure, "button", "hx-get", path)
		if pwaFolderAttr(retry, "hx-post") != "" {
			t.Fatalf("повтор должен перечитать папку: %v", retry.Attr)
		}
		denyFolder.Store(false)
		ready := request(http.MethodGet, pwaFolderAttr(retry, "hx-get"), owner, "", nil, nil, http.StatusOK)
		assertIdle(ready)
		crumb = pwaFolderTag(t, ready, "button", "class", "crumb")
		if pwaFolderAttr(crumb, "hx-get") != folders || !strings.Contains(ready, subject) || strings.Contains(ready, "Не удалось открыть папку") {
			t.Fatal("повтор не показал письма либо изменил путь назад")
		}
	})
}

func pwaFolderFeed(t *testing.T, page string) html.Token {
	t.Helper()
	return pwaFolderTag(t, page, "div", "id", "feed")
}

func pwaFolderTag(t *testing.T, page, tag, key, value string) html.Token {
	t.Helper()
	z := html.NewTokenizer(strings.NewReader(page))
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		if kind == html.StartTagToken {
			node := z.Token()
			if node.Data == tag && pwaFolderAttr(node, key) == value {
				return node
			}
		}
	}
	t.Fatalf("в ответе нет элемента %s с %s=%q", tag, key, value)
	return html.Token{}
}

func pwaFolderAttr(node html.Token, name string) string {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}
