package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskReplyQuote(t *testing.T) {
	s, st := testServer(t)
	const login = "mail@example.org"
	o := ewstest.New(login, "local-fixture")
	defer o.Close()
	now := time.Date(2026, 12, 25, 11, 30, 0, 0, time.Local)
	const sender = "anna@example.org"
	body := "Предлагаю пятницу.\r\n\r\n> Договорились\r\n" + strings.Repeat("история ", 1200) + "\r\nСамая первая строка"
	o.AddMessage("inbox", ewstest.Message("reply@example.org", sender, login, "Сроки", body), false, now)
	a := &store.Account{Name: "Test", Email: login, Kind: store.AccountKindEWS, EWSURL: o.URL(), EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveDeskSignatures(a.Name, `{"reply":1,"items":[{"name":"Ответ","text":"С уважением, Иван"}]}`); err != nil {
		t.Fatal(err)
	}
	get := func(addr string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	editor := func(addr string) Component {
		t.Helper()
		for _, c := range get(addr).Components {
			if c.ID == "mail-editor" {
				return c
			}
		}
		t.Fatalf("no editor on %s", addr)
		return Component{}
	}
	folder := get(mailClientScreen + "folder~" + clientPosition(engine.MailPosition{Account: a.Name, Folder: "INBOX"}))
	if len(folder.Panel) != 1 {
		t.Fatalf("messages: %d", len(folder.Panel))
	}
	_, code, _ := strings.Cut(folder.Panel[0].ID, "~")
	for _, mode := range []string{"live-reply", "live-all"} {
		screen := mailClientScreen + mode + "~" + code
		form := editor(screen)
		params := map[string]string{}
		for _, f := range form.Fields {
			params[f.Name] = f.Value
		}
		text := params["body"]
		if params["to"] != sender || !strings.HasPrefix(text, "\n\nС уважением, Иван\n\n"+sender) || !strings.Contains(text, "\n> Предлагаю пятницу.\n> \n> > Договорились") || !strings.HasSuffix(text, "\n> Самая первая строка") {
			t.Fatalf("%s to=%q body=%.155q (%d bytes)", mode, params["to"], text, len(text))
		}
		params["body"] = "Всё в силе." + strings.Replace(text, "Предлагаю пятницу.", "Пятница.", 1)
		next, err := s.clientMailActions(actionRequest{Action: "mail_draft_save", Screen: screen, Target: form.Submit.Target, Params: params, desk: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := editor(next).Fields[5].Value; got != params["body"] {
			t.Fatalf("draft changed: %.150q", got)
		}
		saved, err := st.MailDraft(strings.TrimPrefix(next, mailClientScreen+"draft~"))
		if err != nil || saved.Content.InReplyTo == "" || len(saved.Content.Files) != 0 {
			t.Fatalf("thread or files: %v", err)
		}
	}
	m := &store.Message{Account: a.Name, MessageID: "archive@example.org", FromAddr: sender, FromName: "Анна", Subject: "Сроки", Date: now, Snippet: "Короткая выжимка", Status: store.StatusPending}
	if err := st.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveBody(m.ID, store.Body{HTML: "<p>План &amp; сроки</p><script>hidden()</script><p>История</p>"}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"reply", "all"} {
		draft, err := s.eng.DraftFromArchive(m.ID, mode)
		if err != nil || draft.Content.Text != "\n\nАнна <anna@example.org> · 25.12.2026 11:30:\n> План & сроки\n> История" {
			t.Fatalf("archive %s %q %v", mode, draft.Content.Text, err)
		}
	}
}

func TestDeskLiveMailSchedule(t *testing.T) {
	s, st := testServer(t)
	a, _, _ := demoExchange(t, time.Now())
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	for _, params := range []map[string]string{{"mode": "timer", "minutes": "30"}, {"mode": "auto"}} {
		if _, err := s.saveDeskMailPreferences(actionRequest{Action: "desk_mail_sync", Target: a.Name, Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	conf := s.eng.MailConf(a.Name)
	if conf.SyncMode != "auto" || conf.SyncMinutes != 30 {
		t.Fatalf("mode %q interval %d", conf.SyncMode, conf.SyncMinutes)
	}
	delay := deskRetryDelay(0, false)
	if delay != time.Second {
		t.Fatal(delay)
	}
	for range 12 {
		delay = deskRetryDelay(delay, false)
	}
	if delay != 5*time.Minute || deskRetryDelay(delay, true) != time.Second {
		t.Fatal(delay)
	}
}

func TestDeskLiveMailScheduleReconnect(t *testing.T) {
	s, st := testServer(t)
	const login = "mail@example.org"
	o := ewstest.New(login, "local-fixture")
	defer o.Close()
	var streams atomic.Int32
	drop := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		switch {
		case bytes.Contains(raw, []byte("<m:Subscribe>")):
			fmt.Fprint(w, `<Envelope><Body><SubscribeResponse><ResponseMessages><SubscribeResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><SubscriptionId>test</SubscriptionId></SubscribeResponseMessage></ResponseMessages></SubscribeResponse></Body></Envelope>`)
		case bytes.Contains(raw, []byte("<m:GetStreamingEvents>")):
			n := streams.Add(1)
			fmt.Fprint(w, "<Envelope><Body><ResponseCode>NoError</ResponseCode></Body></Envelope>")
			w.(http.Flusher).Flush()
			if n == 1 {
				select {
				case <-drop:
				case <-r.Context().Done():
				}
				return // TCP closed without a final ConnectionStatus
			}
			<-r.Context().Done()
		case bytes.Contains(raw, []byte("<m:Unsubscribe>")):
			fmt.Fprint(w, "<Envelope/>")
		default:
			o.Config.Handler.ServeHTTP(w, r)
		}
	}))
	defer proxy.Close()
	a := &store.Account{Name: "Test", Email: login, Kind: store.AccountKindEWS, EWSURL: proxy.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	d := &s.deskData.syncer
	d.parent = ctx
	boxes := s.eng.DeskMailConfigs()
	s.watchDeskBoxes(boxes)
	s.watchDeskBoxes(boxes)
	key := deskMailboxKey(a.Name, boxes[a.Name])
	wait := func(stream int32, unread string) {
		t.Helper()
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			folders := s.deskData.folders.get(key, nil)
			if streams.Load() == stream && d.status(a.Name) == "В реальном времени" && !folders.loading {
				for _, f := range folders.items {
					if f.name == "INBOX" && f.badge == unread {
						return
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("want stream %d and unread %q, got %d, %s", stream, unread, streams.Load(), d.status(a.Name))
	}
	wait(1, "")
	close(drop)
	o.AddMessage("inbox", ewstest.Message("gap@example.org", "anna@example.org", login, "Во время разрыва", "Тест"), false, time.Now())
	wait(2, "1")
}
