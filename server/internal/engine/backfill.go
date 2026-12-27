package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/emersion/go-imap/v2"
)

const backfillBatch = 25

// BackfillProgress — подтверждённые позиции и размер последнего списка INBOX.
func (e *Engine) BackfillProgress() (done, total int64) {
	return e.backfillDone.Load(), e.backfillTotal.Load()
}

type backfillMailbox interface {
	InboxUIDs() (uint32, []imap.UID, error)
	InboxEnvelopes([]imap.UID) ([]*mail.Fetched, error)
	FetchByUIDs([]imap.UID) ([]*mail.Fetched, error)
}

type backfillCheckpoint struct {
	Validity uint32      `json:"validity"`
	Checked  imap.UIDSet `json:"checked"`
}

func (e *Engine) backfillWithMailLock(ctx context.Context) (int, error) {
	sess, err := e.dialAccount(e.conf.Mail)
	if err != nil {
		return 0, err
	}
	defer sess.Close()

	rules, err := e.store.Rules()
	if err != nil {
		return 0, err
	}
	readOnly := e.MailboxReadOnly(e.conf.Mail.Name)
	return e.backfillFrom(ctx, sess, func(f *mail.Fetched) error {
		return e.processFetched(ctx, sess, f, rules, e.conf.Mail.Name, readOnly)
	})
}

func (e *Engine) backfillFrom(ctx context.Context, sess backfillMailbox, process func(*mail.Fetched) error) (confirmed int, err error) {
	validity, uids, err := sess.InboxUIDs()
	if err != nil {
		return 0, err
	}
	if validity == 0 {
		return 0, fmt.Errorf("IMAP не вернул UIDVALIDITY для «Входящих»")
	}
	account := e.conf.Mail
	// у ящика Exchange своего сервера IMAP-хоста нет: сервер — адрес EWS
	address := fmt.Sprintf("%s\x00%s\x00%s\x00%d", account.Name, account.Username, account.IMAPHost+account.EWSURL, account.IMAPPort)
	key := fmt.Sprintf("mail.backfill.inbox.%x", sha256.Sum256([]byte(address)))
	var progress backfillCheckpoint
	raw := e.store.Setting(key, "")
	if json.Unmarshal([]byte(raw), &progress) != nil || progress.Validity != validity || progress.Checked.Dynamic() {
		progress = backfillCheckpoint{Validity: validity}
	}

	seen := 0
	batch := make([]imap.UID, 0, backfillBatch)
	for _, uid := range uids {
		if progress.Checked.Contains(uid) {
			seen++
		} else if len(batch) < backfillBatch {
			batch = append(batch, uid)
		}
	}
	e.backfillTotal.Store(int64(len(uids)))
	e.backfillDone.Store(int64(seen))
	if len(batch) == 0 {
		return 0, nil
	}

	// Сохраняем и частично обработанную пачку. Следующий проход повторит
	// только позиции, для которых проверка или обработка не завершилась.
	defer func() {
		if confirmed == 0 {
			return
		}
		data, saveErr := json.Marshal(progress)
		if saveErr == nil {
			saveErr = e.store.SetSetting(key, string(data))
		}
		if saveErr != nil {
			err = errors.Join(err, fmt.Errorf("сохранить прогресс разбора: %w", saveErr))
			confirmed = 0
			return
		}
		e.backfillDone.Add(int64(confirmed))
	}()
	mark := func(uid uint32) {
		position := imap.UID(uid)
		if !progress.Checked.Contains(position) {
			progress.Checked.AddNum(position)
			confirmed++
		}
	}

	headers, err := sess.InboxEnvelopes(batch)
	if err != nil {
		return confirmed, err
	}
	var unread []imap.UID
	for _, f := range headers {
		if err := ctx.Err(); err != nil {
			return confirmed, err
		}
		known, err := e.store.KnownMessage(f.MessageID)
		if err != nil {
			return confirmed, err
		}
		if known {
			mark(f.UID)
		} else {
			unread = append(unread, imap.UID(f.UID))
		}
	}
	if len(unread) == 0 {
		return confirmed, nil
	}

	messages, err := sess.FetchByUIDs(unread)
	if err != nil {
		return confirmed, err
	}
	for _, f := range messages {
		if err := ctx.Err(); err != nil {
			return confirmed, err
		}
		if err := process(f); err != nil {
			return confirmed, err
		}
		mark(f.UID)
	}
	return confirmed, nil
}
