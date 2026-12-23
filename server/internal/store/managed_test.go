package store

import (
	"path/filepath"
	"testing"
)

func TestManagedRestartKeepsEvidenceAndRequiresOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	scope := ExecutorScope{"station", "managed/test", "Pi"}
	run := func(r ExecutorRequest) ExecutorStatus {
		t.Helper()
		j, e := s.Executor(t.Context(), scope, r)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	j := run(ExecutorRequest{Operation: "create", Request: "one", Goal: "Проверка", Checks: []string{"ПК", "Телефон"}})
	next := func() ExecutorStatus {
		t.Helper()
		j, e := s.ManagedNext(t.Context(), scope, "session", 3)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	j = next()
	if !j.Run {
		t.Fatal("не выдан шаг")
	}
	run(ExecutorRequest{Operation: "pass", Session: "session", ID: j.ID, Revision: j.Revision, Result: "Готово", Evidence: "1440 px"})
	j = next()
	if j.Next != "Телефон" {
		t.Fatal(j)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverManaged(); err != nil {
		t.Fatal(err)
	}
	current := run(ExecutorRequest{Operation: "status", ID: j.ID})
	if current.State != ExecPaused || current.Revision <= j.Revision || current.Turns != 2 || current.Checks[0].State != StepDone || next().Run {
		t.Fatalf("перезапуск: %+v", current)
	}
	if _, err = s.Executor(t.Context(), scope, ExecutorRequest{Operation: "pass", ID: j.ID, Revision: j.Revision, Session: "session", Result: "старое", Evidence: "старое"}); err == nil {
		t.Fatal("принят просроченный отчёт")
	}
}
