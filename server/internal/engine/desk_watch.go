package engine

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

func (e *Engine) WatchDeskMail(ctx context.Context, name string, ready, changed func()) error {
	if _, err := e.mailClientAccount(name, false); err != nil {
		return err
	}
	acct, _ := e.mailAccount(name)
	if e.isEWS(acct) {
		acct, err := e.ewsUse(name)
		if err != nil {
			return err
		}
		c, err := ews.NewClient(ews.Config{URL: acct.EWSURL, Login: acct.Username, Password: acct.IMAPPassword(), Auth: acct.EWSAuth, CAFile: acct.EWSCA})
		if err != nil {
			return err
		}
		err = c.WatchInbox(ctx, ready, changed)
		if ctx.Err() == nil && err != nil {
			e.ewsResult(acct, err)
		}
		return err
	}
	var tokens mail.TokenSource
	if acct.Auth == "gmail" && name == e.conf.Mail.Name {
		tokens = e.tokens
	}
	return mail.WatchInbox(ctx, acct, tokens, ready, changed)
}
