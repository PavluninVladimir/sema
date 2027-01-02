package engine

import (
	"context"
	"errors"
	"net/mail"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	imapmail "github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errGmailTransfer = errors.New("Для передачи нужен ящик Gmail с паролем приложения")

// Передаём только параметры получения почты. Ссылки на секреты SMTP,
// OAuth, сертификаты, локальные задания и сведения о сеансах остаются на Mac.
func gmailTransferFields(c store.MailConf) store.MailConf {
	return store.MailConf{
		Auth: c.Auth, Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password,
		Purpose: c.Purpose, Mode: c.Mode, SyncMode: c.SyncMode, SyncMinutes: c.SyncMinutes,
		Archive: c.Archive, Junk: c.Junk, Skip: c.Skip, FetchDays: c.FetchDays, JunkDays: c.JunkDays,
		KeepDays: c.KeepDays, PurgeOther: c.PurgeOther, CollectReceipts: c.CollectReceipts,
		CollectAttention: c.CollectAttention, Collect: c.Collect, Outbound: c.Outbound,
	}
}

func validGmailTransfer(c store.MailConf) bool {
	if c.Auth != store.AuthAppPassword || c.Host != "imap.gmail.com" || c.Port != 993 ||
		len(c.Username) > 254 || c.Username != strings.ToLower(c.Username) ||
		len(c.Password) > 256 || strings.TrimSpace(c.Password) == "" || strings.ContainsAny(c.Password, "\r\n\x00") {
		return false
	}
	a, err := mail.ParseAddress(c.Username)
	if err != nil || a.Address != c.Username || strings.ContainsAny(c.Username, "/\\") {
		return false
	}
	if !slices.Contains([]string{"", store.PurposePersonal, store.PurposeWork}, c.Purpose) ||
		!slices.Contains([]string{"", store.ModeReadOnly, store.ModeTidy}, c.Mode) ||
		!slices.Contains([]string{"", "auto", "timer"}, c.SyncMode) ||
		!slices.Contains([]int{0, 1, 2, 5, 10, 15, 30, 60}, c.SyncMinutes) ||
		c.FetchDays < -1 || c.FetchDays > 365 || c.JunkDays < 0 || c.JunkDays > 365 || c.KeepDays < 0 || c.KeepDays > 3650 ||
		len(c.Skip) > 512 || len(c.Collect) > 128 {
		return false
	}
	for _, f := range append([]string{c.Archive, c.Junk}, c.Skip...) {
		if len(f) > 1024 || strings.ContainsAny(f, "\r\n\x00") {
			return false
		}
	}
	for k := range c.Collect {
		if len(k) == 0 || len(k) > 128 || strings.ContainsAny(k, "\r\n\x00") {
			return false
		}
	}
	return true
}

func (e *Engine) gmailTransferConfig(account string) (store.MailConf, error) {
	if account == "" || !e.store.IsSourceDesk() || e.RequireMailSource(account) != nil {
		return store.MailConf{}, errGmailTransfer
	}
	a, ok := e.accountByName(account)
	if !ok || a.Auth != "password" || a.IMAPHost != "imap.gmail.com" || a.IMAPPort != 993 {
		return store.MailConf{}, errGmailTransfer
	}
	c := gmailTransferFields(*e.deskMailConfig(a))
	if c.Username != a.Username || !validGmailTransfer(c) {
		return store.MailConf{}, errGmailTransfer
	}
	return c, nil
}

func checkGmailTransfer(ctx context.Context, c store.MailConf) (store.MailConf, error) {
	return verifyTransferredGmail(ctx, c, func(acct config.Mail, guard func() error) error {
		s, err := imapmail.DialGuarded(acct, nil, guard)
		if err != nil {
			return err
		}
		s.Close()
		return nil
	})
}

func verifyTransferredGmail(ctx context.Context, c store.MailConf, login func(config.Mail, func() error) error) (store.MailConf, error) {
	if !validGmailTransfer(c) || !reflect.DeepEqual(c, gmailTransferFields(c)) {
		return store.MailConf{}, errGmailTransfer
	}
	if err := ctx.Err(); err != nil {
		return store.MailConf{}, err
	}
	acct := config.Mail{Name: c.Username, Username: c.Username, Auth: "password", IMAPHost: "imap.gmail.com", IMAPPort: 993, Password: c.Password}
	if err := login(acct, ctx.Err); err != nil {
		// Не возвращаем ответ IMAP, который может содержать личные данные.
		return store.MailConf{}, errors.New("Серверу не удалось войти в Gmail. Проверьте подключение и пароль приложения")
	}
	if err := ctx.Err(); err != nil {
		return store.MailConf{}, err
	}
	c.Connected = time.Now().Format(time.RFC3339)
	return c, nil
}
