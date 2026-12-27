package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/google/uuid"
)

func linkedAgenda(t *testing.T, incoming string) (*Federation, *Federation, AgendaWork) {
	t.Helper()
	a, b, group := linked(t)
	q := req(t, a, group, AgendaReserve)
	q.Resource, q.Purpose = "local", "agenda"
	route := "remote:" + grant(t, a, node(t, b).ID, "out", q, "allow")
	grant(t, b, node(t, a).ID, "in", q, incoming)
	prefs, rev, err := a.s.AgendaSettings()
	fedCheck(t, err)
	prefs.Mode = ProfileHybrid
	prefs.Routes = []AgendaRoute{{From: "local", To: route}}
	fedCheck(t, a.s.SaveAgendaSettings(prefs, rev))
	fedCheck(t, b.s.SetProfileMode(ProfileHybrid))
	start := time.Now().UTC().Truncate(time.Minute).Add(time.Hour)
	event := calendar.Event{ID: "test-source", Calendar: "local", Start: start, End: start.Add(time.Hour)}
	fedCheck(t, a.s.RecordAgendaUpdates(AgendaSourceUpdate{Event: event, Targets: []string{route}}))
	items, err := a.s.PendingAgendaWork()
	fedCheck(t, err)
	if len(items) != 1 {
		t.Fatal(items)
	}
	return a, b, items[0]
}

func firstAgendaAttempt(t *testing.T, a *Federation, w AgendaWork) *WorkItem {
	t.Helper()
	if err := a.SendBusy(t.Context(), w); !errors.Is(err, ErrFWait) {
		t.Fatal(err)
	}
	items, err := a.s.TakeAgendaWork(10, time.Minute)
	fedCheck(t, err)
	if len(items) != 1 {
		t.Fatal(items)
	}
	return items[0]
}

func TestAgendaFederationRecoversLostReplyAndOldRunningReceipt(t *testing.T) {
	a, b, w := linkedAgenda(t, "allow")
	ctx := t.Context()
	item := firstAgendaAttempt(t, a, w)
	id := item.Ref
	if err := a.Run(ctx, id); !errors.Is(err, ErrFWait) {
		t.Fatal(err)
	}
	fedCheck(t, b.Run(ctx, id))
	// Симулируем старую сборку: интервал уже записан, квитанция потеряна.
	_, err := b.s.db.Exec("UPDATE federation_requests SET status='running',result='' WHERE id=?", id)
	fedCheck(t, err)
	fedCheck(t, b.Run(ctx, id))
	if reply, err := b.Result(id); err != nil || reply.Status != "completed" {
		t.Fatalf("потерянная квитанция не восстановилась: %+v %v", reply, err)
	}

	relay := a.Relay
	a.Relay = func(ctx context.Context, agent string, p Packet) (Packet, error) {
		_, err := relay(ctx, agent, p)
		fedCheck(t, err)
		return Packet{}, errors.New("потеря ответа")
	}
	fedCheck(t, a.SetLimit("attempts", 1))
	fedCheck(t, a.Run(ctx, id))
	fedCheck(t, a.s.FinishWork(item.ID))
	if j, _, err := a.job(id); err != nil || j.Status != "reconciliation_required" {
		t.Fatalf("не сохранён неизвестный результат: %+v %v", j, err)
	}

	a.Relay = relay
	retried := firstAgendaAttempt(t, a, w)
	if retried.Ref != id {
		t.Fatalf("до срока поменялся идентификатор: %s", retried.Ref)
	}
	fedCheck(t, a.Run(ctx, id))
	fedCheck(t, a.SendBusy(ctx, w))
	events, err := b.s.CalendarEvents(w.Start, w.End)
	fedCheck(t, err)
	if len(events) != 1 {
		t.Fatalf("повтор изменил число резервов: %+v", events)
	}
}

func TestAgendaFederationExpiredAttemptKeepsCorrelationAndRefusal(t *testing.T) {
	for _, mode := range []string{"allow", "ask"} {
		t.Run(mode, func(t *testing.T) {
			a, b, w := linkedAgenda(t, mode)
			ctx := t.Context()
			first := firstAgendaAttempt(t, a, w)
			if err := a.Run(ctx, first.Ref); !errors.Is(err, ErrFWait) {
				t.Fatal(err)
			}
			remote, q, err := b.job(first.Ref)
			fedCheck(t, err)
			if mode == "ask" {
				fedCheck(t, b.Approve(remote.ID, remote.Digest, false))
			} else {
				fedCheck(t, b.Run(ctx, first.Ref))
			}
			fedCheck(t, a.s.FinishWork(first.ID))
			for _, f := range []*Federation{a, b} {
				_, err := f.s.db.Exec("UPDATE federation_requests SET deadline=? WHERE id=?", time.Now().Add(-time.Minute).Unix(), first.Ref)
				fedCheck(t, err)
				f.View()
			}
			second := firstAgendaAttempt(t, a, w)
			_, next, err := a.job(second.Ref)
			fedCheck(t, err)
			if next.ID == q.ID || next.Correlation != q.Correlation || *next.Interval != *q.Interval {
				t.Fatalf("повтор сменил данные резерва: %+v", next)
			}
			if mode == "allow" {
				if err := a.Run(ctx, second.Ref); !errors.Is(err, ErrFWait) {
					t.Fatal(err)
				}
				fedCheck(t, b.Run(ctx, second.Ref))
				fedCheck(t, a.Run(ctx, second.Ref))
				fedCheck(t, a.SendBusy(ctx, w))
			} else {
				fedCheck(t, a.Run(ctx, second.Ref))
				if err := a.SendBusy(ctx, w); !errors.Is(err, ErrFederation) {
					t.Fatalf("после отказа поставлен новый запрос: %v", err)
				}
				if _, _, err := b.job(second.Ref); err == nil {
					t.Fatal("у получателя создан запрос после отказа")
				}
			}
			events, err := b.s.CalendarEvents(w.Start, w.End)
			fedCheck(t, err)
			if (mode == "allow" && len(events) != 1) || (mode == "ask" && len(events) != 0) {
				t.Fatalf("неожиданные резервы: %+v", events)
			}
		})
	}
}

func TestAgendaFederationChecksRightsAtSendAndWrite(t *testing.T) {
	a, b, w := linkedAgenda(t, "allow")
	ctx := t.Context()
	item := firstAgendaAttempt(t, a, w)
	_, q, err := a.job(item.Ref)
	fedCheck(t, err)
	if err := a.Run(ctx, q.ID); !errors.Is(err, ErrFWait) {
		t.Fatal(err)
	}
	fedCheck(t, a.s.SetProfileMode(ProfileLocal))
	_, err = a.s.db.Exec("UPDATE federation_requests SET status='running' WHERE id=?", q.ID)
	fedCheck(t, err)
	a.Relay = func(context.Context, string, Packet) (Packet, error) {
		t.Fatal("отозванный пакет дошёл до канала")
		return Packet{}, nil
	}
	peer, err := a.peer(node(t, b).ID)
	fedCheck(t, err)
	if _, err := a.exchange(ctx, peer, FedMessage{Operation: "rpc", Request: q}); err == nil {
		t.Fatal("отозванный пакет разрешён")
	}

	_, err = b.s.db.Exec("UPDATE federation_requests SET status='running' WHERE id=?", q.ID)
	fedCheck(t, err)
	fedCheck(t, b.s.SetSetting("agents.federation", "0"))
	if err := b.applyBusy(ctx, node(t, a).ID, q); !errors.Is(err, ErrFederation) {
		t.Fatalf("отозванная запись: %v", err)
	}
	events, err := b.s.CalendarEvents(w.Start, w.End)
	fedCheck(t, err)
	if len(events) != 0 {
		t.Fatal(events)
	}
}

func TestAgendaFederationDelivery(t *testing.T) {
	a, b, g := linked(t)
	ctx := t.Context()
	na, nb := node(t, a), node(t, b)
	q := req(t, a, g, AgendaReserve)
	q.Resource, q.Purpose = "local", "agenda"
	rid := grant(t, a, nb.ID, "out", q, "allow")
	in := grant(t, b, na.ID, "in", q, "allow")
	dest := "remote:" + rid
	prefs, rev, err := a.s.AgendaSettings()
	fedCheck(t, err)
	prefs.Mode = ProfileHybrid
	prefs.Routes = []AgendaRoute{{From: "local", To: dest}}
	fedCheck(t, a.s.SaveAgendaSettings(prefs, rev))
	fedCheck(t, b.s.SetProfileMode(ProfileHybrid))
	start := time.Now().UTC().Truncate(time.Minute).Add(time.Hour)
	ev := calendar.Event{ID: "PRIVATE-123", Calendar: "local", Title: "PRIVATE", Place: "PRIVATE", Notes: "PRIVATE", Attendees: []string{"PRIVATE"}, Start: start, End: start.Add(time.Hour)}
	process := func(remove bool) string {
		t.Helper()
		fedCheck(t, a.s.RecordAgendaUpdates(AgendaSourceUpdate{Event: ev, Targets: []string{dest}, Remove: remove}))
		pending, err := a.s.PendingAgendaWork()
		fedCheck(t, err)
		if len(pending) != 1 {
			t.Fatalf("ожидающие резервы %v", pending)
		}
		w := pending[0]
		for range 2 {
			if err := a.SendBusy(ctx, w); !errors.Is(err, ErrFWait) {
				t.Fatalf("постановка %v", err)
			}
		}
		items, err := a.s.TakeAgendaWork(10, time.Minute)
		fedCheck(t, err)
		if len(items) != 1 {
			t.Fatalf("очередь %v", items)
		}
		id := items[0].Ref
		_, body, err := a.job(id)
		fedCheck(t, err)
		if strings.Contains(encode(body), "PRIVATE") || body.Interval == nil || body.Interval.Remove != remove {
			t.Fatal("небезопасный пакет")
		}
		if err := a.Run(ctx, id); !errors.Is(err, ErrFWait) {
			t.Fatalf("доставка %v", err)
		}
		fedCheck(t, b.Run(ctx, id))
		fedCheck(t, a.Run(ctx, id))
		fedCheck(t, a.SendBusy(ctx, w))
		fedCheck(t, a.s.FinishAgendaWork(w))
		return id
	}
	read := func(n int) {
		t.Helper()
		rows, err := b.s.CalendarEvents(start.Add(-time.Hour), start.Add(5*time.Hour))
		fedCheck(t, err)
		if len(rows) != n || n > 0 && (!rows[0].Start.Equal(ev.Start) || rows[0].ReservationKey == "" || strings.Contains(encode(rows[0]), "PRIVATE")) {
			t.Fatalf("получатель %+v", rows)
		}
	}
	first := process(false)
	read(1)
	_, old, err := b.job(first)
	fedCheck(t, err)
	ev.Start, ev.End = ev.Start.Add(time.Hour), ev.End.Add(time.Hour)
	process(false)
	read(1)
	process(true)
	read(0)
	old.ID = uuid.NewString()
	if _, err = b.Accept(ctx, na.ID, old); err != nil {
		t.Fatal(err)
	}
	fedCheck(t, b.Run(ctx, old.ID))
	read(0)
	fedCheck(t, b.DropGrant(in))
	if _, err = b.Result(first); err == nil {
		t.Fatal("результат после отзыва")
	}
}

func TestAgendaProfileRejectsText(t *testing.T) {
	a, b, g := linked(t)
	q := req(t, a, g, "tasks.count")
	grant(t, a, node(t, b).ID, "out", q, "allow")
	for _, mode := range []string{ProfileLocal, ProfileHybrid} {
		fedCheck(t, a.s.SetProfileMode(mode))
		if _, err := a.Submit(t.Context(), node(t, b).ID, q); err == nil {
			t.Fatal(mode)
		}
	}
	q = req(t, a, g, AgendaReserve)
	q.Resource, q.Purpose = "local", "agenda"
	grant(t, b, node(t, a).ID, "in", q, "allow")
	q.Interval = &BusyInterval{Key: uuid.NewString(), Generation: 1, Start: 1, End: 2}
	for _, edit := range []func(*Request){
		func(x *Request) { x.Query = "обычный текст" },
		func(x *Request) { x.Record = "secret" },
		func(x *Request) { x.Interval = nil },
		func(x *Request) { x.Change = &Change{Value: "PRIVATE"} },
		func(x *Request) { x.Interval = &BusyInterval{Key: uuid.NewString(), Generation: 1, Start: 2, End: 1} },
	} {
		r := q
		edit(&r)
		if _, err := b.Accept(t.Context(), node(t, a).ID, r); err == nil {
			t.Fatal("принята произвольная нагрузка")
		}
	}
	fedCheck(t, b.s.SetProfileMode(ProfileLocal))
	if _, err := b.Accept(t.Context(), node(t, a).ID, q); err == nil {
		t.Fatal("локальный режим принял поручение")
	}
}
