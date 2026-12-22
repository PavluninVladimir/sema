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

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskAdjacentExchangeLetter(t *testing.T) {
	s, st := testServer(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		q := string(raw)
		if !strings.Contains(q, "item:Body") || strings.Contains(q, "IncludeMimeContent") || !strings.Contains(q, "GetItem") {
			t.Error("unexpected EWS operation")
			w.WriteHeader(400)
			return
		}
		requests.Add(1)
		id := "one"
		if strings.Contains(q, `Id="two"`) {
			id = "two"
		}
		time.Sleep(250 * time.Millisecond)
		fmt.Fprintf(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><Items><Message><ItemId Id="%s"/><Body BodyType="HTML"><![CDATA[<p>Письмо %s</p><img src="https://invalid.example/remote">]]></Body></Message></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`, id, id)
	}))
	defer server.Close()
	acc := &store.Account{Name: "Тест", Email: "a@example.org", Kind: store.AccountKindEWS, EWSURL: server.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: "a@example.org", Password: "dummy"}
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	k := deskMailboxKey(acc.Name, s.eng.DeskMailConfigs()[acc.Name])
	cache := &s.deskData.mail
	_, err := cache.read(deskMailKey{k, "INBOX", 0, 0, 100, 0}, func() (deskMailValue, error) {
		return deskMailValue{validity: 1, entries: []mail.FolderEntry{
			{Fetched: mail.Fetched{UID: 91, MessageID: "<one@example.test>", Subject: "Первое"}, ExchangeID: "one"},
			{Fetched: mail.Fetched{UID: 18, MessageID: "<two@example.test>", Subject: "Второе"}, ExchangeID: "two"},
		}}, nil
	})
	if err != nil || requests.Load() != 0 {
		t.Fatal("headers fetched bodies", err)
	}
	read := func(uid uint32, want string) time.Duration {
		start := time.Now()
		pos := engine.MailPosition{Account: acc.Name, Folder: "INBOX", Validity: 1, UID: uid}
		doc := &Document{desk: true, deskLive: true, deskSource: k}
		if err := s.buildClientFolderLetter(doc, pos, clientPosition(pos), ""); err != nil {
			t.Fatal(err)
		}
		for _, c := range doc.Components {
			if c.Style == "mail-html" && strings.Contains(c.Text, want) && !strings.Contains(c.Text, "https:") {
				return time.Since(start)
			}
		}
		t.Fatal("missing HTML for", want)
		return 0
	}
	cold := read(91, "Письмо one")
	cache.mu.Lock()
	row := cache.items[deskMailKey{k, "INBOX", 1, 18, 0, 0}]
	if row == nil {
		cache.mu.Unlock()
		t.Fatal("no neighbor requested")
	}
	done := row.ready
	cache.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout")
		}
	}
	warm := read(18, "Письмо two")
	back := read(91, "Письмо one")
	t.Logf("EWS 250ms. First document %v, neighbor %v, return %v, GetItem requests %d", cold, warm, back, requests.Load())
	if requests.Load() != 2 {
		t.Fatal("repeated EWS request")
	}
}
