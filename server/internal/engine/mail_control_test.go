package engine

import (
	"context"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMailControlProfile(t *testing.T) {
	d, h, desktop, server := pairedControlEngines(t)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	d.store.SetSourceDesk(true)
	h.conf.Mail = config.Mail{Name: "server-name", Username: "user@example.org", Auth: "gmail"}
	d.conf.Mail = config.Mail{Name: "desk-name", Username: "user@example.org", Auth: "gmail"}
	fields := []string{"headers", "body"}
	grant := func() error { return h.ChangeMailControl(ctx, "grant", desktop.ID, h.conf.Mail.Name, fields) }
	transfer := func() error {
		return d.TransferReviewedMail(ctx, server.ID, "", fields, map[string]string{"desk-name": "user@example.org"})
	}
	if grant() == nil || transfer() == nil {
		t.Fatal("unconnected account")
	}
	check(h.store.SaveMailConf(h.conf.Mail.Name, &store.MailConf{Connected: "2026-01-02T03:04:05Z"}))
	check(grant())
	d.conf.Extra = []config.Mail{{Name: "unapproved", Username: "else@example.org", Auth: "gmail"}}
	if transfer() == nil {
		t.Fatal("stale review")
	}
	can, err := d.store.CanRunSource("mail", "desk-name")
	check(err)
	if !can {
		t.Fatal("partial transfer")
	}
	d.conf.Extra = nil
	check(transfer())
	can, err = d.store.CanRunSource("mail", "desk-name")
	check(err)
	if can {
		t.Fatal("desk still fetches")
	}
	if err = d.store.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: "desk-name", Executor: "local", Mode: "query"}); err == nil {
		t.Fatal("bypassed transfer")
	}
	cal, err := d.store.CanRunSource("calendar", "desk-name")
	check(err)
	if !cal {
		t.Fatal("calendar changed")
	}
	msg := &store.Message{Account: "server-name", MessageID: "test-incoming", Subject: "hello", Status: store.StatusInboxOK, Date: time.Now()}
	check(h.store.InsertMessage(msg))
	check(h.store.SaveBody(msg.ID, store.Body{Text: "test body"}))
	syncNow := func() error { return d.ChangeMailControl(ctx, "sync", server.ID, "desk-name", nil) }
	check(syncNow())
	check(syncNow())
	m, err := d.store.MailboxMessage("desk-name", msg.MessageID)
	check(err)
	if m == nil || m.Subject != "hello" {
		t.Fatal("missing copy")
	}
	bodies, err := d.store.Bodies([]int64{m.ID})
	check(err)
	if bodies[m.ID].Text != "test body" {
		t.Fatal("missing body")
	}
	check(h.ChangeMailControl(ctx, "revoke", desktop.ID, "server-name", nil))
	if syncNow() == nil {
		t.Fatal("revoked grant still active")
	}
	if can, _ = d.store.CanRunSource("mail", "desk-name"); can {
		t.Fatal("silent fallback")
	}
	check(d.ChangeMailControl(ctx, "return", server.ID, "desk-name", nil))
	if can, _ = d.store.CanRunSource("mail", "desk-name"); !can {
		t.Fatal("route not restored")
	}
}
