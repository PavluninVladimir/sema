package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
)

// Заменяем только доставку пакета. Поручение исполняет штатный такт очереди.
func TestAgendaQueueWithoutMailOrModel(t *testing.T) {
	ctx := t.Context()
	newNode := func() (*Engine, *store.Store, *store.Federation, store.FedNode) {
		e, s := newTestEngine(t, "", nil)
		if mail, model := e.Configured(); mail || model {
			t.Fatal("нужен пустой профиль")
		}
		box, err := secret.New(uuid.NewString())
		fedOK(t, err)
		s.UseSecretBox(box)
		fedOK(t, s.SaveSecret(&store.Secret{Name: "agents:root-cert", Kind: store.SecretOther}, uuid.NewString()))
		fedOK(t, s.SaveAgent(&store.Agent{Name: "relay", State: store.AgentOK, Fingerprint: "local", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
		fedOK(t, s.SaveSetting(FederationEnabled, "true"))
		fedOK(t, s.SetSetting(queueLoadKey, "0"))
		fedOK(t, s.SetSetting("queue.min_free_mb", "0"))
		fedOK(t, s.SetProfileMode(store.ProfileHybrid))
		e.ensureBuiltinTasks()
		f := e.Federation()
		n, err := f.Identity()
		fedOK(t, err)
		return e, s, f, n
	}
	ea, sa, a, na := newNode()
	eb, sb, b, nb := newNode()
	a.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
		return b.Receive(c, "relay", p)
	}
	b.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
		return a.Receive(c, "relay", p)
	}
	group, err := a.NewGroup("Стенд")
	fedOK(t, err)
	code, err := a.Invite("relay", group, time.Minute)
	fedOK(t, err)
	_, err = b.Join(ctx, "relay", code)
	fedOK(t, err)
	fedOK(t, a.Confirm(ctx, nb.ID, nb.Fingerprint()))
	fedOK(t, b.Confirm(ctx, na.ID, na.Fingerprint()))
	rule := store.FedRule{Group: group, Operation: store.AgendaReserve, Version: "1", Resource: "local", Mode: "allow", User: "owner", Purpose: "agenda", Class: "project", Fields: []string{"status"}, Until: time.Now().Unix() + 300, Remaining: 4, Bytes: 8192}
	rule.Peer, rule.Direction = nb.ID, "out"
	rid, err := a.Grant(rule)
	fedOK(t, err)
	rule.Peer, rule.Direction = na.ID, "in"
	_, err = b.Grant(rule)
	fedOK(t, err)
	settings, rev, err := sa.AgendaSettings()
	fedOK(t, err)
	target := "remote:" + rid
	settings.Routes = []store.AgendaRoute{{From: "local", To: target}}
	fedOK(t, sa.SaveAgendaSettings(settings, rev))
	start := time.Now().UTC().Truncate(time.Minute)
	ev := calendar.Event{ID: "личная встреча", Calendar: "local", Title: "Частная", Start: start, End: start.Add(time.Hour)}
	fedOK(t, sa.SaveCalendarEvent(ev, store.AgendaSourceUpdate{Event: ev, Targets: []string{target}}))
	pending, err := sa.PendingAgendaWork()
	fedOK(t, err)
	if len(pending) != 1 {
		t.Fatal(pending)
	}
	if err = a.SendBusy(ctx, pending[0]); !errors.Is(err, store.ErrFWait) {
		t.Fatal(err)
	}
	fedOK(t, sb.Enqueue(WorkFileParse, "личный файл", "", 99))
	run := func(e *Engine, st *store.Store) {
		tasks, err := st.Tasks()
		fedOK(t, err)
		for _, task := range tasks {
			if task.System == WorkerQueue {
				e.runTask(ctx, task, true)
				return
			}
		}
		t.Fatal("нет очереди")
	}
	run(ea, sa)
	run(eb, sb)
	items, err := sb.CalendarEvents(start, ev.End)
	fedOK(t, err)
	if len(items) != 1 || items[0].ReservationKey == "" || items[0].Title == ev.Title {
		t.Fatalf("резерв не получен: %+v", items)
	}
	untouched, err := sb.WorkList(WorkFileParse, "waiting", 5)
	fedOK(t, err)
	if len(untouched) != 1 || untouched[0].Attempts != 0 {
		t.Fatal("взята другая работа")
	}
	fedOK(t, sa.BumpWork(store.WorkFederation))
	run(ea, sa)
	fedOK(t, a.SendBusy(ctx, pending[0]))
}
