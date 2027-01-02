package mail

import (
	"context"
	"errors"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"time"
)

// Наблюдатель получает отдельное соединение. Его обработчики не блокируют
// разбор ответов IMAP и не делают запись на сервере.
func WatchInbox(ctx context.Context, conf config.Mail, tokens TokenSource, ready, changed func()) error {
	return WatchInboxGuarded(ctx, conf, tokens, nil, ready, changed)
}

// WatchInboxGuarded also checks access before reconnecting or sending IMAP commands.
func WatchInboxGuarded(ctx context.Context, conf config.Mail, tokens TokenSource, check func() error, ready, changed func()) error {
	events := make(chan struct{}, 1)
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	sess, err := dialIMAP(conf, tokens, &imapclient.Options{UnilateralDataHandler: &imapclient.UnilateralDataHandler{
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				signal()
			}
		},
		Expunge: func(uint32) { signal() },
		Fetch:   func(*imapclient.FetchMessageData) { signal() },
	}}, check)
	if err != nil {
		return err
	}
	return watchIdle(ctx, sess.c, events, ready, changed)
}

func watchIdle(ctx context.Context, c *imapclient.Client, events <-chan struct{}, ready, changed func()) error {
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if !c.Caps().Has(imap.CapIdle) {
		return errors.New("нет IMAP IDLE")
	}
	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return err
	}
	cmd, err := c.Idle()
	if err != nil {
		return err
	}
	defer cmd.Close()
	ready()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	keep := time.NewTimer(26 * time.Minute)
	defer keep.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		case <-keep.C:
			return nil
		case <-events:
			changed()
		}
	}
}
