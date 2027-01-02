package engine

import (
	"context"
	"errors"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
)

func TestGmailHandoff(t *testing.T) {
	d, h, desktop, server := pairedControlEngines(t)
	d.store.SetSourceDesk(true)
	const u = "test@example.org"
	d.conf.Mail = config.Mail{Name: u, Username: u, Auth: "password", IMAPHost: "imap.gmail.com", IMAPPort: 993, Password: "example-app-password"}
	transfer := func() error { return d.TransferGmail(context.Background(), server.ID, u, u) }
	if err := transfer(); err != ErrGmailPending {
		t.Fatalf("offer: %v", err)
	}
	offers := h.GmailOffers()
	if len(offers) != 1 || offers[0].Peer != desktop.ID || offers[0].Email != u || offers[0].Approved {
		t.Fatal("missing request")
	}
	if h.DecideGmail("invalid", true) == nil || h.DecideGmail(offers[0].ID, true) != nil {
		t.Fatal("consent")
	}
	h.mailControl.verify = func(ctx context.Context, c store.MailConf) (store.MailConf, error) {
		return c, errors.New("fake login failure")
	}
	if transfer() == nil || len(h.GmailOffers()) != 0 || d.RequireMailSource(u) != nil {
		t.Fatal("failed login should consume permission and leave route intact")
	}
	if transfer() != ErrGmailPending || h.DecideGmail(h.GmailOffers()[0].ID, true) != nil {
		t.Fatal("retry")
	}
	h.mailControl.verify = func(ctx context.Context, c store.MailConf) (store.MailConf, error) {
		return verifyTransferredGmail(ctx, c, func(m config.Mail, g func() error) error {
			if m.Password != d.conf.Mail.Password {
				t.Fatal("password mismatch")
			}
			return g()
		})
	}
	if err := transfer(); err != nil {
		t.Fatal(err)
	}
	if d.RequireMailSource(u) == nil || !h.mailReady(u) || len(h.GmailOffers()) != 0 || h.DecideGmail(offers[0].ID, true) == nil {
		t.Fatal("handoff did not switch route")
	}
}
