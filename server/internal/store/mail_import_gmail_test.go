package store

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func gmailFixture(t *testing.T) (*Store, MailConf, MailLink) {
	t.Helper()
	a, b, _ := linked(t)
	c := MailConf{Auth: AuthAppPassword, Username: "test@example.org", Host: "imap.gmail.com", Port: 993, Password: "synthetic-pass-for-import", Mode: ModeReadOnly, Connected: time.Now().Format(time.RFC3339)}
	return a.s, c, MailLink{Account: c.Username, Grant: true, Peer: node(t, b).ID, Identity: strings.Repeat("a", 64), Fields: []string{"headers", "body"}}
}

func TestImportGmailControl(t *testing.T) {
	s, c, g := gmailFixture(t)
	fedCheck(t, s.ImportGmailControl(c, g))
	raw, ok := s.rawSecret(AccountSecretName(c.Username))
	if !ok || !secret.Encrypted(raw) || strings.Contains(raw, c.Password) {
		t.Fatal("не зашифрован пароль")
	}
	for _, key := range []string{accountsKey, mailConfKey} {
		if strings.Contains(s.Setting(key, ""), c.Password) {
			t.Fatal("пароль в настройке")
		}
	}
	accounts, err := s.Accounts()
	fedCheck(t, err)
	if len(accounts) != 1 || accounts[0].Password != c.Password || s.MailConf(c.Username).Mode != c.Mode {
		t.Fatal("не удалось восстановить настройки ящика")
	}
	links, err := s.MailLinks()
	fedCheck(t, err)
	if len(links) != 1 || !links[0].Bound || !links[0].Grant || links[0].Peer != g.Peer {
		t.Fatal("неверная привязка получателя")
	}
	c.Password = "replacement"
	if s.ImportGmailControl(c, g) == nil {
		t.Fatal("повторный импорт перезаписал ящик")
	}
	if v, _ := s.rawSecret(AccountSecretName(c.Username)); v != raw {
		t.Fatal("изменился исходный секрет")
	}
}

func TestImportGmailControlRollback(t *testing.T) {
	for _, tc := range []string{"no key", "desk", "wrong peer", "wrong account", "late failure", "conflict"} {
		t.Run(tc, func(t *testing.T) {
			s, c, g := gmailFixture(t)
			switch tc {
			case "no key":
				s.UseSecretBox(nil)
			case "desk":
				s.SetSourceDesk(true)
			case "wrong peer":
				g.Peer = "unknown"
			case "wrong account":
				g.Account = "different@example.org"
			case "late failure":
				_, err := s.db.Exec(`CREATE TRIGGER fail_config BEFORE INSERT ON settings WHEN NEW.key='mailconf.json' BEGIN SELECT RAISE(ABORT,'test'); END`)
				fedCheck(t, err)
			case "conflict":
				fedCheck(t, s.SaveMailConf(c.Username, &MailConf{Mode: ModeReadOnly}))
			}
			before := s.Setting(mailConfKey, "")
			if s.ImportGmailControl(c, g) == nil {
				t.Fatal("ожидался отказ")
			}
			if _, ok := s.rawSecret(AccountSecretName(c.Username)); ok {
				t.Fatal("остался секрет")
			}
			links, err := s.MailLinks()
			fedCheck(t, err)
			if len(links) != 0 || s.Setting(accountsKey, "") != "" || s.Setting(mailConfKey, "") != before {
				t.Fatal("неполный откат")
			}
		})
	}
}
