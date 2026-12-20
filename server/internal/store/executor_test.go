package store

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestExecutorTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	who := ExecutorScope{"station", "dir", "Pi"}
	send := func(r ExecutorRequest) ExecutorStatus {
		t.Helper()
		v, err := s.Executor(t.Context(), who, r)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	plan := ExecutorRequest{Operation: "create", Request: "a", Goal: "Почта", Checks: []string{"Реализация", "Мобильная проверка"}}
	st := send(plan)
	if send(plan).ID != st.ID {
		t.Fatal("дубль")
	}
	plan.Goal = "другая"
	if _, err := s.Executor(t.Context(), who, plan); err == nil {
		t.Fatal("подмена плана")
	}
	command := func(op string) ExecutorRequest {
		return ExecutorRequest{Operation: op, Session: "session-a", ID: st.ID, Revision: st.Revision}
	}
	update := func(op string) { t.Helper(); st = send(command(op)) }
	approve := func(act string) {
		t.Helper()
		if err := s.ControlExecutor(t.Context(), st.ID, st.State, act); err != nil {
			t.Fatal(err)
		}
		update("status")
	}
	claim := command("claim")
	var wg sync.WaitGroup
	results := make(chan ExecutorStatus, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := s.Executor(t.Context(), who, claim); err == nil {
				results <- v
			}
		}()
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatal("двойной захват или потеря шага", len(results))
	}
	st = <-results
	if !st.Run {
		t.Fatal("нет разрешения на ход")
	}
	report := command("pass")
	report.Result = "готово"
	if _, err := s.Executor(t.Context(), who, report); err == nil {
		t.Fatal("без доказательств")
	}
	report.Evidence = "сборка 1"
	stolen := report
	stolen.Session = "session-b"
	if _, err := s.Executor(t.Context(), who, stolen); err == nil {
		t.Fatal("отчёт из другого сеанса")
	}
	st = send(report)
	if _, err := s.Executor(t.Context(), who, report); err == nil {
		t.Fatal("повтор отчёта")
	}
	update("claim")
	r := command("fail")
	r.Result = "поиск обрезан"
	r.Evidence = "320 px"
	st = send(r)
	if st.State != ExecReady || !strings.Contains(st.Next, "повторно") || st.Checks[1].State != StepTodo {
		t.Fatal(st)
	}
	update("claim")
	old := command("pass")
	old.Result = "исправлено"
	old.Evidence = "320 px"
	approve("pause")
	if _, err := s.Executor(t.Context(), who, command("claim")); err == nil {
		t.Fatal("автоматический выход из паузы")
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	update("status")
	if st.State != ExecPaused || st.Checks[0].Result != "готово · сборка 1" {
		t.Fatal(st)
	}
	approve("resume")
	if _, err := s.Executor(t.Context(), who, old); err == nil {
		t.Fatal("устаревший отчёт")
	}
	update("claim")
	q := command("ask")
	q.Result = "Ожидаю разрешения"
	st = send(q)
	if st.State != ExecWaiting || st.Run || st.Next != "" {
		t.Fatal(st)
	}
	if _, err := s.Executor(t.Context(), who, command("resume")); err == nil {
		t.Fatal("агент сам подтвердил")
	}
	if s.ControlExecutor(t.Context(), st.ID, st.State, "resume") == nil {
		t.Fatal("нет ответа владельца")
	}
	if err = s.ResumeManaged(t.Context(), st.ID, st.Revision, st.State, "Разрешаю проверку"); err != nil {
		t.Fatal(err)
	}
	update("status")
	update("claim")
	if !strings.Contains(st.Next, "Разрешаю проверку") {
		t.Fatal(st)
	}
	old.Revision = st.Revision
	st = send(old)
	if st.State != ExecDone || st.Run || st.Next != "" {
		t.Fatal(st)
	}
	if _, err := s.Executor(t.Context(), who, command("claim")); err == nil {
		t.Fatal("повтор закрытого")
	}
}
func TestExecutorConfirmAndAttemptLimit(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	who := ExecutorScope{"station", "dir", "Qwen Code"}
	plan := ExecutorRequest{Operation: "create", Request: "b", Goal: "Поиск", Checks: []string{"Проверка"}, Confirm: true}
	v, err := s.Executor(t.Context(), who, plan)
	if err != nil || v.State != ExecWaiting || v.Run {
		t.Fatal(v, err)
	}
	if err = s.ControlExecutor(t.Context(), v.ID, v.State, "resume"); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"status", "claim", "fail"} {
		v, err = s.Executor(t.Context(), who, ExecutorRequest{Operation: op, ID: v.ID, Session: "one", Revision: v.Revision, MaxTries: 1, Result: "нет прогресса", Evidence: "сборка 1"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if v.State != ExecWaiting || v.Run || v.Next != "" || !strings.Contains(v.Reason, "предел попыток") {
		t.Fatal(v)
	}
}
