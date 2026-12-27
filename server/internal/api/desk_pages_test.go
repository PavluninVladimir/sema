package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskExchangePageHistory(t *testing.T) {
	s, st := testServer(t)
	const login = "mail@example.org"
	office := ewstest.New(login, "local-fixture")
	defer office.Close()
	populate := func(n int) {
		id := fmt.Sprintf("m%d@example.org", n)
		office.AddMessage("inbox", ewstest.Message(id, "a@example.org", login, fmt.Sprintf("message %d", n), "body"), false, time.Date(2026, 1, 1, 0, n, 0, 0, time.UTC))
	}
	for n := 1; n <= 123; n++ {
		populate(n)
	}
	account := &store.Account{Name: "Test", Email: login, Kind: store.AccountKindEWS, EWSURL: office.URL(), EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{account}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	folder := mailClientScreen + "folder~" + clientPosition(engine.MailPosition{Account: account.Name, Folder: "INBOX"})
	read := func(target string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(target, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		if d.MailPage == nil || d.ActiveTab != folder || d.Active != folder {
			t.Fatalf("invalid folder metadata %q %q %+v", d.ActiveTab, d.Active, d.Components)
		}
		return d
	}
	first := read(folder)
	if first.MailPage.Total != 123 || len(first.Panel) != 50 || first.MailPage.Next == "" {
		t.Fatal(first.MailPage, len(first.Panel))
	}
	populate(124)
	second := read(first.MailPage.Next)
	if second.MailPage.Total != 124 || len(second.Panel) != 50 || second.MailPage.Next == "" {
		t.Fatal(second.MailPage, len(second.Panel))
	}
	third := read(second.MailPage.Next)
	if len(third.Panel) != 23 || third.MailPage.Next != "" {
		t.Fatal(third.MailPage, len(third.Panel))
	}
	seen := map[string]bool{}
	for _, d := range []*Document{first, second, third} {
		for _, row := range d.Panel {
			if seen[row.ID] || !row.Unread || row.Subtitle == "message 124" {
				t.Fatalf("unexpected row %+v", row)
			}
			seen[row.ID] = true
			pos, err := parseClientPosition(strings.TrimPrefix(row.ID, mailClientScreen+"letter~"), true)
			if err != nil || pos.Before != 0 || pos.PageKey != "" || pos.Account != account.Name {
				t.Fatalf("bad link %+v %v", pos, err)
			}
		}
	}
	if len(seen) != 123 {
		t.Fatal(len(seen))
	}
	cursor, err := parseClientPosition(strings.TrimPrefix(first.MailPage.Next, mailClientScreen+"folder~"), false)
	if err != nil {
		t.Fatal(err)
	}
	cursor.Folder = "Archive"
	if err := s.buildClientFolders(&Document{deskLive: true, deskSource: deskMailboxKey(account.Name, s.eng.DeskMailConfigs()[account.Name])}, "folder", clientPosition(cursor), 50); err == nil {
		t.Fatal("cursor from another folder")
	}
	d, err := s.buildScreenForPhone(third.Panel[22].ID, "", "", 0, false, false, deskLayout)
	if err != nil || d.ActiveTab != folder || d.Heading != third.Panel[22].Subtitle {
		t.Fatalf("old letter failed: %v %q", err, d.Heading)
	}

	if d.MailSender == nil || !d.MailSender.Exchange || d.MailSender.Email != "a@example.org" || d.MailSender.Key == "" || d.MailSender.Key != third.Panel[22].SenderKey {
		t.Fatalf("sender %+v", d.MailSender)
	}
	for _, op := range []string{"sender_photo", "sender_contact"} {
		answer := s.deskAssist(context.Background(), deskQuestion{Op: op, Screen: third.Panel[22].ID, Query: "different-account"})
		if answer.Photo != "" || answer.Contact != nil || answer.Status != "" {
			t.Fatal("mismatched sender lookup")
		}
	}
}

func TestDeskOpenAndMarkRead(t *testing.T) {
	s, st := testServer(t)
	const login = "mail@example.org"
	o := ewstest.New(login, "local-fixture")
	defer o.Close()
	for i := 0; i < 2; i++ {
		o.AddMessage("inbox", ewstest.Message(fmt.Sprintf("test%d@example.org", i), "a@example.org", login, "subject", "body"), false, time.Now().Add(time.Duration(i)*time.Minute))
	}
	a := &store.Account{Name: "Test", Email: login, Kind: store.AccountKindEWS, EWSURL: o.URL(), EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	folder := mailClientScreen + "folder~" + clientPosition(engine.MailPosition{Account: a.Name, Folder: "INBOX"})
	get := func(addr string) *Document {
		d, err := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	before := get(folder)
	if len(before.Panel) != 2 || !before.Panel[0].Unread {
		t.Fatalf("expected unread folder %d", len(before.Panel))
	}
	addr := before.Panel[0].ID
	letter := get(addr)
	if !get(folder).Panel[0].Unread {
		t.Fatal("prefetch changed read flag")
	}
	for _, flag := range []string{"read", "unread"} {
		var action Action
		for _, v := range letter.ToolbarMenu {
			if v.Action == "mail_client_flag" && strings.HasSuffix(v.Target, "."+flag) {
				action = v
			}
		}
		if action.Target == "" {
			t.Fatalf("no %s action", flag)
		}
		if _, err := s.execute(actionRequest{ctx: context.Background(), desk: true, Action: action.Action, Screen: addr, Target: action.Target}); err != nil {
			t.Fatal(err)
		}
		after := get(folder)
		if after.Panel[0].Unread != (flag == "unread") || !after.Panel[1].Unread || !before.Panel[0].Unread {
			t.Fatal("wrong cached flag")
		}
		s.deskData.mail.forget(a.Name, "")
		letter = get(addr)
		if get(folder).Panel[0].Unread != (flag == "unread") {
			t.Fatal("wrong server flag")
		}
	}
}
