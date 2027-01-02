package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestExchangeSourceRouteSeparatesMailAndCalendar(t *testing.T) {
	e, st, provider := ewsEngine(t)
	set := func(kind, executor string) {
		t.Helper()
		if err := st.SetSourceRoute(store.SourceRoute{Kind: kind, ID: ewsBox, Executor: executor, Mode: "query"}); err != nil {
			t.Fatal(err)
		}
	}
	st.SetSourceDesk(true)
	set("mail", "server")
	provider.ResetOps()
	acct := mustAcct(t, e)
	assertBlocked := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrSourceAssignedElsewhere) {
			t.Fatalf("ожидался запрет назначения, получили %v", err)
		}
	}
	_, err := e.dialAccount(acct)
	assertBlocked(err)
	_, err = e.dialEWSPreview(ewsBox, true, nil, nil)
	assertBlocked(err)
	_, err = e.ConnectMailbox(t.Context(), ewsBox)
	assertBlocked(err)
	assertBlocked(e.WatchDeskMail(t.Context(), ewsBox, func() {}, func() {}))
	assertBlocked(e.sendFrom(ewsBox, ewsBox, []string{"petr@corp.example"}, nil))
	_, err = e.DeskExchangeFiles(ewsBox, []string{"attachment"}, 100)
	assertBlocked(err)
	if ops := provider.Ops(); len(ops) != 0 {
		t.Fatalf("почта дошла до Exchange: %v", ops)
	}

	from := time.Now()
	_, err = e.ExchangeEvents(t.Context(), ewsBox, from, from.Add(time.Hour))
	if errors.Is(err, ErrSourceAssignedElsewhere) || len(provider.Ops()) == 0 {
		t.Fatalf("назначение почты ограничило календарь: %v, %v", err, provider.Ops())
	}

	set("mail", "local")
	set("calendar", "server")
	provider.ResetOps()
	_, err = e.ExchangeEvents(t.Context(), ewsBox, from, from.Add(time.Hour))
	assertBlocked(err)
	_, err = e.DeskMeetingFiles(ewsBox, []string{"attachment"}, 100)
	assertBlocked(err)
	if ops := provider.Ops(); len(ops) != 0 {
		t.Fatalf("календарь дошёл до Exchange: %v", ops)
	}
	session, err := e.dialAccount(acct)
	if err != nil {
		t.Fatalf("назначение календаря ограничило почту: %v", err)
	}
	session.Close()
}

func TestOpenExchangeSessionStopsAfterMailReassignment(t *testing.T) {
	e, st, provider := ewsEngine(t)
	st.SetSourceDesk(true)
	session, err := e.dialAccount(mustAcct(t, e))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: ewsBox, Executor: "server", Mode: "query"}); err != nil {
		t.Fatal(err)
	}
	provider.ResetOps()
	if _, err := session.FetchInbox(); err == nil {
		t.Fatal("открытый сеанс принял запрос после передачи ящика")
	}
	if ops := provider.Ops(); len(ops) != 0 {
		t.Fatalf("запрос после передачи дошёл до Exchange: %v", ops)
	}
}
