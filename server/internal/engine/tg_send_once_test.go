package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/tg"
)

// sendRecorder — отправка по кнопке без сети: считает вызовы и умеет
// задержать первый, пока не придёт второй нажим.
type sendRecorder struct {
	mu    sync.Mutex
	sent  []string
	rids  []int64
	hold  chan struct{} // не nil — первый вызов ждёт, пока канал не закроют
	err   error
	calls chan struct{}
}

func (r *sendRecorder) SendWithID(ctx context.Context, _ tg.Peer, rid int64, text string) error {
	r.mu.Lock()
	first := len(r.sent) == 0
	r.sent = append(r.sent, text)
	r.rids = append(r.rids, rid)
	hold := r.hold
	r.mu.Unlock()
	if r.calls != nil {
		r.calls <- struct{}{}
	}
	if first && hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.err
}

func (r *sendRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}

// sendOnceSetup — учётка с отправкой, чат собеседника и черновик Сёмы,
// который ждёт кнопки.
func sendOnceSetup(t *testing.T) (*Engine, *store.Store, *sendRecorder, int64) {
	t.Helper()
	e, st := newTestEngine(t, "модель", nil)
	createTGAccounts(t, st)
	if err := e.SaveTGCreds("12345", "abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveTGChat(&store.TGChat{Account: testTGAccount, ID: 9, Title: "Ольга", Kind: "user", Access: 1, Reply: true}); err != nil {
		t.Fatal(err)
	}
	rec := &sendRecorder{}
	e.tgSendVia = rec
	id, err := st.AddTGOutbox(&store.TGOutbox{Account: testTGAccount, ChatID: 9, Who: "Ольга", Text: "Буду в пятницу к десяти"})
	if err != nil {
		t.Fatal(err)
	}
	return e, st, rec, id
}

// Два нажатия «Отправить» почти одновременно — телефон и Сёма на Mac или
// повтор запроса. Проверка «ждёт кнопки», отправка и отметка «отправлено»
// шли без захвата, и собеседник получал сообщение дважды (A04 в
// openspec/changes/add-agent-harness).
func TestTGDraftDoublePressSendsOnce(t *testing.T) {
	e, st, rec, id := sendOnceSetup(t)
	rec.hold = make(chan struct{})
	rec.calls = make(chan struct{}, 4)

	errs := make(chan error, 2)
	go func() { errs <- e.ApproveTGSend(context.Background(), id) }()
	select {
	case <-rec.calls: // первый нажим уже в отправке
	case <-time.After(5 * time.Second):
		t.Fatal("первая отправка не началась")
	}
	go func() { errs <- e.ApproveTGSend(context.Background(), id) }()
	second := <-errs // второй нажим заканчивается, пока первый висит в сети
	select {
	case <-rec.calls:
		t.Error("второе нажатие тоже ушло в Telegram")
	default:
	}
	close(rec.hold)
	first := <-errs

	if first != nil {
		t.Fatalf("первое нажатие не отправило: %v", first)
	}
	if second == nil {
		t.Error("второе нажатие не получило отказа")
	}
	if n := rec.count(); n != 1 {
		t.Fatalf("сообщение ушло %d раз, нужно один", n)
	}
	if o, _ := st.TGOutboxByID(id); o.State != "sent" {
		t.Errorf("черновик в состоянии %q, нужно sent", o.State)
	}
}

// Отказ Telegram — черновик отклонён с причиной, а не завис «отправляется».
func TestTGDraftSendErrorIsRecorded(t *testing.T) {
	e, st, rec, id := sendOnceSetup(t)
	rec.err = errors.New("PEER_FLOOD")
	if err := e.ApproveTGSend(context.Background(), id); err == nil {
		t.Fatal("ошибка Telegram не дошла до кнопки")
	}
	o, _ := st.TGOutboxByID(id)
	if o.State != "rejected" || o.Note != "PEER_FLOOD" {
		t.Fatalf("после отказа черновик %q с причиной %q", o.State, o.Note)
	}
	if err := e.ApproveTGSend(context.Background(), id); err == nil || rec.count() != 1 {
		t.Fatalf("решённый черновик ушёл ещё раз: ошибка %v, отправок %d", err, rec.count())
	}
}
