package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/emersion/go-imap/v2"
)

type backfillTestMailbox struct {
	uids     []imap.UID
	headers  map[imap.UID]*mail.Fetched
	validity uint32
	fetched  []imap.UID
}

func (m *backfillTestMailbox) InboxUIDs() (uint32, []imap.UID, error) {
	return m.validity, m.uids, nil
}

func (m *backfillTestMailbox) InboxEnvelopes(uids []imap.UID) ([]*mail.Fetched, error) {
	results := make([]*mail.Fetched, 0, len(uids))
	for _, uid := range uids {
		if f := m.headers[uid]; f != nil {
			results = append(results, f)
		}
	}
	return results, nil
}

func (m *backfillTestMailbox) FetchByUIDs(uids []imap.UID) ([]*mail.Fetched, error) {
	m.fetched = append(m.fetched, uids...)
	return m.InboxEnvelopes(uids)
}

func TestBackfillAdvancesPastKnownMessagesWithNewUID(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	account := e.conf.Mail.Name
	box := &backfillTestMailbox{validity: 10, headers: map[imap.UID]*mail.Fetched{}}
	for i := backfillBatch + 1; i > 0; i-- {
		id := fmt.Sprintf("<fixture-%d@example.test>", i)
		uid := imap.UID(100 + i)
		box.uids = append(box.uids, uid)
		box.headers[uid] = &mail.Fetched{MessageID: id, UID: uint32(uid)}
		if i > 1 {
			if err := st.InsertMessage(&store.Message{Account: account, MessageID: id, UID: uint32(i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	run := func(eng *Engine) (int, error) {
		ctx := context.Background()
		return eng.backfillFrom(ctx, box, func(f *mail.Fetched) error {
			return eng.processFetched(ctx, nil, f, nil, account, true)
		})
	}
	if n, err := run(e); err != nil || n != backfillBatch {
		t.Fatalf("первая пачка: %d, %v", n, err)
	}
	restarted, err := New(e.conf, st)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := run(restarted); err != nil || n != 1 {
		t.Fatalf("следующий проход должен добрать старое письмо, а не повторить ту же пачку: %d, %v", n, err)
	}
	if len(box.fetched) != 1 || box.fetched[0] != 101 {
		t.Fatalf("скачаны тела знакомых писем: %v", box.fetched)
	}
}

func TestBackfillInvalidatesOldPositionsAndSavesPartialProgress(t *testing.T) {
	e, _ := newTestEngine(t, "", nil)
	ctx := context.Background()
	box := &backfillTestMailbox{
		validity: 10,
		uids:     []imap.UID{20, 10},
		headers: map[imap.UID]*mail.Fetched{
			20: {UID: 20, MessageID: "<first@example.test>"},
			10: {UID: 10, MessageID: "<second@example.test>"},
		},
	}
	failure := errors.New("временная ошибка обработки")
	var called []uint32
	n, err := e.backfillFrom(ctx, box, func(f *mail.Fetched) error {
		called = append(called, f.UID)
		if f.UID == 10 {
			return failure
		}
		return nil
	})
	if n != 1 || !errors.Is(err, failure) {
		t.Fatalf("прерванная пачка: %d, %v", n, err)
	}
	called = nil
	run := func(f *mail.Fetched) error {
		called = append(called, f.UID)
		return nil
	}
	n, err = e.backfillFrom(ctx, box, run)
	if n != 1 || err != nil || len(called) != 1 || called[0] != 10 {
		t.Fatalf("необработанный UID не повторился отдельно: %d, %v, %v", n, err, called)
	}
	// В новом поколении IMAP тот же UID указывает на другое письмо.
	box.validity++
	box.uids = []imap.UID{20}
	box.headers[20].MessageID = "<new@example.test>"
	called = nil
	n, err = e.backfillFrom(ctx, box, run)
	if n != 1 || err != nil || len(called) != 1 || called[0] != 20 {
		t.Fatalf("старый UID скрыл новое письмо: %d, %v, %v", n, err, called)
	}
	if done, total := e.BackfillProgress(); done != 1 || total != 1 {
		t.Fatalf("счётчик нового поколения: %d из %d", done, total)
	}
}
