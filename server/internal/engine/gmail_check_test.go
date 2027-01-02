package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestGmailTransferConfig(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	const user = "test@example.org"
	e.conf.Mail = config.Mail{Name: user, Username: user, Auth: "password", IMAPHost: "imap.gmail.com", IMAPPort: 993, Password: "example-app-password"}
	if _, err := e.gmailTransferConfig(user); err == nil {
		t.Fatal("server cannot export credentials")
	}
	st.SetSourceDesk(true)
	if err := st.SaveMailConf(user, &store.MailConf{Purpose: store.PurposeWork, Mode: store.ModeReadOnly, Secret: "excluded", SMTPSecret: "local", Tasks: []int64{3}, LastErr: "private", Connected: "prior", FetchDays: 30}); err != nil {
		t.Fatal(err)
	}
	c, err := e.gmailTransferConfig(user)
	if err != nil {
		t.Fatal(err)
	}
	if c.Username != user || c.Password != e.conf.Mail.Password || c.Mode != store.ModeReadOnly || c.Purpose != store.PurposeWork || c.FetchDays != 30 || c.LastErr != "" || c.Connected != "" || c.Secret != "" || c.SMTPSecret != "" || len(c.Tasks) != 0 {
		t.Fatal("incorrect export fields")
	}
	e.conf.Mail.IMAPHost = "other.example.org"
	if _, err = e.gmailTransferConfig(user); err == nil {
		t.Fatal("not a Gmail account")
	}
}

func TestGmailTransferVerify(t *testing.T) {
	c := store.MailConf{Auth: store.AuthAppPassword, Username: "test@example.org", Host: "imap.gmail.com", Port: 993, Password: "only-for-test"}
	for _, mutate := range []func(*store.MailConf){
		func(c *store.MailConf) { c.Host = "127.0.0.1" },
		func(c *store.MailConf) { c.Port = 143 },
		func(c *store.MailConf) { c.Auth = store.AuthGoogle },
		func(c *store.MailConf) { c.Password = "" },
		func(c *store.MailConf) { c.Username = "a\r\nb@example.org" },
		func(c *store.MailConf) { c.Connected = "forged" },
		func(c *store.MailConf) { c.Tasks = []int64{2} },
		func(c *store.MailConf) { c.SMTPSecret = "unrelated" },
		func(c *store.MailConf) { c.Skip = []string{"a\nb"} },
		func(c *store.MailConf) { c.Mode = "invalid" },
	} {
		bad := c
		mutate(&bad)
		if _, err := verifyTransferredGmail(context.Background(), bad, func(config.Mail, func() error) error { t.Fatal("dial on invalid input"); return nil }); err == nil {
			t.Fatal("untrusted configuration accepted")
		}
	}
	checked, err := verifyTransferredGmail(context.Background(), c, func(a config.Mail, guard func() error) error {
		if a.IMAPHost != "imap.gmail.com" || a.IMAPPort != 993 || a.Username != c.Username || a.Password != c.Password || a.Auth != "password" {
			t.Fatal("wrong IMAP configuration")
		}
		return guard()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = time.Parse(time.RFC3339, checked.Connected); err != nil {
		t.Fatal(err)
	}
	if got, err := verifyTransferredGmail(context.Background(), c, func(config.Mail, func() error) error { return errors.New(c.Password) }); err == nil || strings.Contains(err.Error(), c.Password) || got.Password != "" || got.Connected != "" {
		t.Fatal("login failure should be private")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = checkGmailTransfer(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancelled check")
	}
}

func TestGmailTransferFromVault(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	st.SetSourceDesk(true)
	const user = "desk@example.org"
	a := &store.Account{Name: user, Email: user, Host: "imap.gmail.com", Port: 993, Password: "example-vault-value"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMailConf(user, &store.MailConf{Auth: store.AuthAppPassword, Username: user, Host: a.Host, Port: a.Port, SyncMinutes: 15, SyncMode: "timer"}); err != nil {
		t.Fatal(err)
	}
	c, err := e.gmailTransferConfig(user)
	if err != nil {
		t.Fatal(err)
	}
	if c.Password != a.Password || c.SyncMinutes != 15 || c.SyncMode != "timer" {
		t.Fatal("missing vault password or sync settings")
	}
}
