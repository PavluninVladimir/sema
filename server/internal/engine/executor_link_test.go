package engine

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestExecutorReplacedLinkCannotContinue(t *testing.T) {
	e, st := newTestEngine(t, "модель", &fakeProvider{answer: "нет"})
	a := &store.Agent{Name: "станция", Fingerprint: "aa", State: store.AgentOK, Can: []string{CanExecutor}, Allowed: []string{CanExecutor}}
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	old, fresh := &link{fingerprint: "aa", since: time.Now()}, &link{fingerprint: "aa", since: time.Now()}
	e.links[a.Name] = fresh
	ask := func(l *link, r store.ExecutorRequest) (store.ExecutorStatus, error) {
		r.Path = "/work"
		r.Client = "Pi"
		r.Session = "session"
		raw, _ := json.Marshal(r)
		ctx := context.WithValue(t.Context(), executorLinkKey{}, l)
		result, err := e.executorAsk(ctx, a.Name, CanExecutor+".v1", raw)
		if err != nil {
			return store.ExecutorStatus{}, err
		}
		return result.(store.ExecutorStatus), nil
	}
	r := store.ExecutorRequest{Operation: "create", Request: "q", Goal: "Проверка", Checks: []string{"Шаг"}}
	if _, err := ask(old, r); err == nil {
		t.Fatal("устаревший канал")
	}
	v, err := ask(fresh, r)
	if err != nil {
		t.Fatal(err)
	}
	v, err = ask(fresh, store.ExecutorRequest{Operation: "claim", ID: v.ID, Revision: v.Revision})
	if err != nil || !v.Run {
		t.Fatal(v, err)
	}
	e.linkClosed(a.Name, old)
	if task, _ := st.Assignment(v.ID); task.State != store.ExecBusy {
		t.Fatal("закрытие старого канала затронуло новый")
	}
	e.linkClosed(a.Name, fresh)
	if task, _ := st.Assignment(v.ID); task.State != store.ExecPaused || task.Question == "" {
		t.Fatal("не остановлено после обрыва")
	}
	if _, err = ask(fresh, r); err == nil {
		t.Fatal("закрытый канал")
	}
}
