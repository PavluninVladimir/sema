package api

import (
	"bytes"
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

func TestDeskInboxBodyOnlyLoadsSelectedLetter(t *testing.T) {
	s, st := testServer(t)
	const login = "desk@example.test"
	const full = "Содержимое за пределами фрагмента"
	const messageID = "<desk-inbox@example.test>"
	o := ewstest.New(login, "local-fixture")
	defer o.Close()
	o.AddMessage("inbox", "From: sender@example.test\r\nTo: "+login+
		"\r\nMessage-ID: <another-desk-inbox@example.test>\r\nSubject: Другое письмо\r\n\r\nЧужой текст", false, time.Now().Add(-time.Hour))
	o.AddMessage("inbox", "From: sender@example.test\r\nTo: "+login+"\r\nMessage-ID: "+messageID+
		"\r\nSubject: Hello\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>"+full+"</p>", false, time.Now())
	var requests, bodies atomic.Int32
	fetching := make(chan struct{})
	release := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("IncludeMimeContent")) && bodies.Add(1) == 1 {
			close(fetching)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				t.Error("ожидание тестового письма истекло")
				return
			}
		}
		for _, change := range []string{"UpdateItem", "MoveItem", "DeleteItem"} {
			if bytes.Contains(raw, []byte(change)) {
				t.Errorf("открытие письма отправило %s", change)
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		o.Config.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	account := &store.Account{Name: "Тест", Email: login, Kind: store.AccountKindEWS,
		EWSURL: proxy.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{account}); err != nil {
		t.Fatal(err)
	}
	m := &store.Message{Account: account.Name, MessageID: messageID, UID: 1, FromAddr: "sender@example.test", Subject: "Hello",
		Snippet: "Только фрагмент", Status: store.StatusInboxOK, Date: time.Now(), Direction: "in"}
	if err := st.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	screen := deskLetterAddress(0, m.ID, "")
	render := func(doc *Document, address string) {
		t.Helper()
		if err := s.deskMail(doc, address, "", "", 10); err != nil {
			t.Fatal(err)
		}
	}
	render(&Document{desk: true, deskLive: true}, "inbox")
	render(&Document{desk: true}, screen)
	render(&Document{pwaLive: true}, screen)
	render(&Document{desk: true, deskLive: true}, mailClientScreen+"unlinked~0~0~")
	if requests.Load() != 0 || len(s.deskData.inboxBodies.entries) != 0 {
		t.Fatal("фоновый просмотр инициировал загрузку")
	}
	st.SetSourceDesk(true)
	if err := st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: account.Name, Executor: "server", Mode: "query"}); err != nil {
		t.Fatal(err)
	}
	remote := &Document{desk: true, deskLive: true}
	render(remote, screen)
	if remote.Notice == nil || !strings.Contains(remote.Notice.Text, "другое устройство") {
		t.Fatalf("ожидалась отметка о локальной копии, получено %+v", remote.Notice)
	}
	if requests.Load() != 0 || len(s.deskData.inboxBodies.entries) != 0 {
		t.Fatal("прочитан ящик, назначенный серверу")
	}
	copied := &store.Message{Account: account.Name, MessageID: "<server-copy@example.test>",
		Subject: "Конверт с сервера", Snippet: "Только фрагмент", Status: store.StatusInboxOK, Date: time.Now(), Direction: "in"}
	if err := st.InsertMessage(copied); err != nil {
		t.Fatal(err)
	}
	const copiedBody = "Текст синхронизированного письма"
	if err := st.SaveBody(copied.ID, store.Body{Text: copiedBody, HTML: "<p>" + copiedBody + "</p>"}); err != nil {
		t.Fatal(err)
	}
	for _, inboxAccount := range []string{"", account.Name} {
		doc := &Document{desk: true, deskLive: true}
		render(doc, deskLetterAddress(0, copied.ID, inboxAccount))
		found := false
		for _, c := range doc.Components {
			found = found || strings.Contains(c.Text, copiedBody)
		}
		if doc.ActivePanel == "" || !found {
			t.Fatalf("копия недоступна во входящих %q", inboxAccount)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("открытие синхронизированной копии обратилось к почтовому серверу")
	}
	if err := st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: account.Name, Executor: "local", Mode: "query"}); err != nil {
		t.Fatal(err)
	}
	s.deskData.inboxBodies.expireAccount(account.Name)

	first := &Document{desk: true, deskLive: true}
	render(first, screen)
	if first.Notice == nil || !strings.Contains(first.Notice.Text, "Загружаем") {
		t.Fatalf("ожидалась отметка загрузки, получено %+v", first.Notice)
	}
	select {
	case <-fetching:
	case <-time.After(5 * time.Second):
		t.Fatal("сервер не получил запрос тела")
	}
	for range 3 {
		render(&Document{desk: true, deskLive: true}, screen)
	}
	close(release)
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		doc := &Document{desk: true, deskLive: true}
		render(doc, screen)
		for _, c := range doc.Components {
			if c.Style == "mail-html" && strings.Contains(c.Text, full) {
				if got := bodies.Load(); got != 1 {
					t.Fatalf("загрузка тела выполнялась %d раз", got)
				}
				return
			}
		}
	}
	t.Fatal("полное письмо не появилось при повторном чтении")
}
