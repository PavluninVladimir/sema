package engine

import (
	"context"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

func (e *Engine) WatchDeskMail(ctx context.Context, name string, ready, changed func()) error {
	if _, err := e.mailClientAccount(name, false); err != nil {
		return err
	}
	acct, _ := e.mailAccount(name)
	check := func() error { return e.RequireMailSource(acct.Name) }
	if err := check(); err != nil {
		return err
	}
	// Остановить уже открытое наблюдение после переназначения ящика.
	watch, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-watch.Done():
				return
			case <-tick.C:
				if err := check(); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	err := e.watchDeskMail(watch, name, check, ready, changed)
	if cause := context.Cause(watch); cause != nil {
		return cause
	}
	return err
}

func (e *Engine) watchDeskMail(ctx context.Context, name string, check func() error, ready, changed func()) error {
	acct, _ := e.mailAccount(name)
	if e.isEWS(acct) {
		acct, err := e.ewsUse("mail", name)
		if err != nil {
			return err
		}
		c, err := ews.NewClient(ews.Config{URL: acct.EWSURL, Login: acct.Username, Password: acct.IMAPPassword(), Auth: acct.EWSAuth, CAFile: acct.EWSCA, BeforeRequest: check})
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
	if err := check(); err != nil {
		return err
	}
	return mail.WatchInboxGuarded(ctx, acct, tokens, check, ready, changed)
}
