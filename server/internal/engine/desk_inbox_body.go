package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// DeskInboxBody reads the original of one archived incoming envelope through
// a separate read-only mailbox session.
func (e *Engine) DeskInboxBody(ctx context.Context, m store.Message) (store.Body, error) {
	var body store.Body
	id := strings.Trim(m.MessageID, " <>")
	if id == "" || strings.ContainsAny(id, "<> \t\r\n") {
		return body, fmt.Errorf("неверный идентификатор письма")
	}
	acct, err := e.mailClientAccount(m.Account, false)
	if err != nil {
		return body, err
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return e.RequireMailSource(acct.Name)
	}
	if err := check(); err != nil {
		return body, err
	}
	sess, conf, err := e.dialConfigured(acct.Name)
	if err != nil {
		return body, err
	}
	defer sess.Close()

	read := func(folder string, hint uint32) (bool, error) {
		if err := check(); err != nil {
			return false, err
		}
		entry, found, err := sess.DeskOpenByMessageID(folder, id, hint, check)
		if found && err == nil {
			body = store.Body{Text: entry.Body.Text, HTML: entry.Body.HTML}
		}
		return found, err
	}
	if !conf.Skipped("INBOX") {
		if found, _ := read("INBOX", m.UID); found {
			return body, check()
		}
	}
	if err := check(); err != nil {
		return body, err
	}
	// A message can have moved since its envelope was saved. Search for
	// that same ID only, and respect the configured exclusions.
	boxes, err := sess.Mailboxes()
	if err != nil {
		return body, err
	}
	for _, box := range boxes {
		if err := check(); err != nil {
			return body, err
		}
		if strings.EqualFold(box.Name, "INBOX") || !box.Selectable() || conf.Skipped(box.Name) {
			continue
		}
		if found, _ := read(box.Name, 0); found {
			return body, check()
		}
	}
	return body, fmt.Errorf("письмо недоступно в почтовом ящике")
}
