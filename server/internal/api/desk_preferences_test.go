package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskAccountPreferences(t *testing.T) {
	s, st := testServer(t)
	acc, _, _ := demoExchange(t, time.Now())
	b := *acc
	b.Name = "Личный"
	b.Email = "home@example.org"
	if err := st.SaveAccounts([]*store.Account{acc, &b}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	save := func(action string, params map[string]string) error {
		_, err := s.deskRefresh(actionRequest{Action: action, Target: acc.Name, Params: params, desk: true})
		return err
	}
	if err := save("desk_mail_signature", map[string]string{"book": `{"new":1,"reply":2,"items":[{"name":"Новое","text":"С уважением,\nИван"},{"name":"Ответ","text":"Иван"}]}`}); err != nil {
		t.Fatal(err)
	}
	if err := save("desk_mail_sync", map[string]string{"mode": "timer", "minutes": "15"}); err != nil {
		t.Fatal(err)
	}
	if err := save("desk_mail_sync", map[string]string{"mode": "timer", "minutes": "-1"}); err == nil {
		t.Fatal("invalid interval")
	}
	conf := s.eng.MailConf(acc.Name)
	if s.signatureBook(acc.Name).New != 1 || conf.SyncMinutes != 15 || conf.SyncMode != "timer" || len(s.signatureBook(b.Name).Items) != 0 {
		t.Fatal("independent mailbox preferences")
	}
	for _, mode := range []string{"new", "live-reply", "forward", "draft"} {
		d := &Document{desk: true, deskLive: true}
		draft := store.MailDraft{Account: acc.Name}
		draft.Content.Text = "\n\n> Исходное"
		if mode == "draft" {
			draft.Revision = 1
			draft.Content.Text = "Уже сохранено"
		}
		if err := s.buildClientCompose(d, draft, mode); err != nil {
			t.Fatal(err)
		}
		fields := d.Components[len(d.Components)-1].Fields
		if len(fields) < 6 {
			t.Fatal("editor missing")
		}
		want := "Иван"
		if mode == "new" {
			want = "С уважением,\nИван"
		}
		if mode == "draft" {
			if fields[5].Value != "Уже сохранено" || len(fields[0].Signatures) != len(fields[0].Options) {
				t.Fatal("draft changed")
			}
		} else if fields[5].Value != "\n\n"+want+"\n\n> Исходное" {
			t.Fatalf("signature in %s", mode)
		}
	}
	if err := save("desk_mail_signature", map[string]string{"book": `{"items":[]}`}); err != nil || len(s.signatureBook(acc.Name).Items) != 0 {
		t.Fatal("clear")
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		d := &Document{desk: true, deskLive: true}
		if err := s.buildSettingsMail(d, entityAddr(mailScreen, acc.Name, mailTabFolders), 0); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(d.Components)
		if strings.Contains(string(raw), "Договоры") && !strings.Contains(string(raw), "вход ещё не выполнялся") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no folders %.600s", raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s.eng.MailConf(acc.Name).Connected != "" {
		t.Fatal("reading settings wrote credentials or status")
	}
}
func TestDeskEventInvalidatesOnlyOwnLists(t *testing.T) {
	k := deskSourceKey{name: "one"}
	mine := deskMailKey{source: k, folder: "INBOX"}
	other := deskMailKey{source: deskSourceKey{name: "two"}, folder: "INBOX"}
	body := mine
	body.uid = 1
	c := deskMailCache{items: map[deskMailKey]*deskCachedMail{}}
	for _, key := range []deskMailKey{mine, other, body} {
		c.items[key] = &deskCachedMail{next: time.Now().Add(time.Hour)}
	}
	c.expirePages(k)
	if !c.items[mine].next.IsZero() || c.items[other].next.IsZero() || c.items[body].next.IsZero() {
		t.Fatal("event isolation")
	}
}
