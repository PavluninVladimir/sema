package engine

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestManagedAccessAndLostAcknowledgement(t *testing.T) {
	e, st := newTestEngine(t, "модель", &fakeProvider{answer: "нет"})
	a := &store.Agent{Name: "станция", Fingerprint: "aa", State: store.AgentOK, Can: []string{CanExecutor, CanManaged}, Allowed: []string{CanExecutor}}
	save := func() {
		t.Helper()
		if err := st.SaveAgent(a); err != nil {
			t.Fatal(err)
		}
	}
	save()
	m := managedMessage{Client: "Pi", Model: "demo", Session: "one", Operation: "poll", Label: "project", Limit: 3, Binding: "key"}
	call := func(ok bool) store.ExecutorStatus {
		t.Helper()
		raw, _ := json.Marshal(m)
		reply, err := e.executorAsk(t.Context(), a.Name, CanExecutor+".managed.v1", raw)
		if (err == nil) != ok {
			t.Fatalf("%s: %v", m.Operation, err)
		}
		status, _ := reply.(store.ExecutorStatus)
		return status
	}
	call(false)
	a.Allowed = []string{CanManaged}
	save()
	call(false)
	a.Allowed = []string{CanManaged, CanExecutor}
	save()
	m.Operation = "create"
	call(false)
	m.Operation = "poll"
	call(true)
	key := e.ManagedProfiles()[0].Key
	if err := st.AddMemoryRule("mask", "test-private-", "демо"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StartManaged(t.Context(), key, "req", "test-private-fixture", "Проверить"); err != ErrManagedSecret {
		t.Fatal("секрет в цели", err)
	}
	if _, err := e.StartManaged(t.Context(), key, "req", "Обзор", ""); err == nil {
		t.Fatal("нет критериев")
	}
	j, err := e.StartManaged(t.Context(), key, "req", "Обзор", "Проверить")
	if err != nil {
		t.Fatal(err)
	}
	claim := call(true)
	if claim.ID != j.ID || !claim.Run || claim.Turns != 1 || call(true).Run {
		t.Fatal("выдача двух ходов")
	}
	m.Session = "two"
	call(false)
	e.agentMu.Lock()
	p := e.managed[key]
	p.until = time.Now().Add(-time.Minute)
	e.agentMu.Unlock()
	e.expireManaged(p)
	if call(true).Run {
		t.Fatal("автостарт после обрыва")
	}
	stopped, _ := st.Assignment(j.ID)
	if stopped.State != store.ExecPaused || stopped.Question == "" {
		t.Fatal(stopped)
	}
	m.Operation, m.ID, m.Revision, m.Result, m.Evidence = "pass", j.ID, claim.Revision, "ok", "evidence"
	call(false)
	_, revision, _ := st.ManagedBinding(j.ID)
	if err := e.ResumeManaged(t.Context(), j.ID, revision, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ResumeManaged(t.Context(), j.ID, revision, ""); err == nil {
		t.Fatal("принята старая команда")
	}
	m.Operation = "poll"
	if !call(true).Run {
		t.Fatal("возобновление владельцем")
	}
	if err := e.RevokeAgent(a.Name); err != nil {
		t.Fatal(err)
	}
	call(false)
	stopped, _ = st.Assignment(j.ID)
	if stopped.State != store.ExecPaused || len(e.ManagedProfiles()) != 0 {
		t.Fatal("отзыв не остановил исполнение")
	}
}
