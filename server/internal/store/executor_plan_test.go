package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExecutorGraphRebuild(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "graph.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	who := ExecutorScope{"station", "project", "Pi"}
	create := ExecutorRequest{Operation: "create", Request: "graph", Goal: "Поиск", MaxTurns: 9, Checks: []string{"Макет", "Поиск", "Ревью", "Релиз"}, Plan: ExecutorPlan{Build: "v1", Budget: 8, Nodes: []ExecutorNode{
		{Role: "design", Model: "design-local", Requirement: "UX-10", Decision: "ADR-1"},
		{Role: "test", After: []int{1}, Model: "qa-local", Component: "Search", Screens: []string{"Файлы", "Почта"}, Test: "TestSearch", Scenario: "Поиск с телефона"},
		{Role: "review", After: []int{1, 2}},
		{Role: "implement", After: []int{3}},
	}}}
	var st ExecutorStatus
	run := func(r ExecutorRequest) {
		t.Helper()
		st, err = db.Executor(ctx, who, r)
		if err != nil {
			t.Fatal(err)
		}
	}
	turn := func(op string) ExecutorRequest {
		return ExecutorRequest{Operation: op, ID: st.ID, Revision: st.Revision, Session: "A", Result: "Проверено", Evidence: "Снимок"}
	}
	run(create)
	if st.Remaining != 8 || st.Current != 1 || len(st.Plan.Blockers(st.Checks, 2)) != 2 {
		t.Fatal(st)
	}
	for _, bad := range []ExecutorPlan{{Budget: 10}, {Budget: -1}, {Budget: 1}, {Nodes: []ExecutorNode{{Role: "test"}}}, {Nodes: []ExecutorNode{{Role: "test", After: []int{2}}, {Role: "review"}, {Role: "design"}, {Role: "fix"}}}} {
		r := create
		r.Plan = bad
		r.Request = "bad"
		if _, e := db.Executor(ctx, who, r); e == nil {
			t.Fatal("неверный план", bad)
		}
	}
	alternate := create
	alternate.Plan.Build = "v2"
	if _, e := db.Executor(ctx, who, alternate); e == nil {
		t.Fatal("подмена при повторе")
	}
	for i := 1; i <= 4; i++ {
		run(turn("claim"))
		if i == 2 && (!strings.Contains(st.Brief, "qa-local") || !strings.Contains(st.Brief, "UI/UX v5.0") || !strings.Contains(st.Brief, "TestSearch")) {
			t.Fatal(st)
		}
		run(turn("pass"))
	}
	if st.State != ExecDone || st.Remaining != 4 {
		t.Fatal(st)
	}
	if err = db.ChangeExecutorBuild(ctx, st.ID, st.Revision, "v2"); err != nil {
		t.Fatal(err)
	}
	if err = db.ChangeExecutorBuild(ctx, st.ID, st.Revision, "v3"); err == nil {
		t.Fatal("старая версия")
	}
	run(create)
	if st.State != ExecPaused || st.Plan.Build != "v2" || st.Current != 2 || st.Checks[0].Result == "" || st.Remaining != 4 {
		t.Fatal(st)
	}
	for _, c := range st.Checks[1:] {
		if c.State != StepTodo || c.DoneAt != "" || c.Result != "" {
			t.Fatal(c)
		}
	}
	if err = db.ControlExecutor(ctx, st.ID, st.State, "resume"); err != nil {
		t.Fatal(err)
	}
	run(turn("status"))
	run(turn("claim"))
	late := turn("pass")
	if err = db.ChangeExecutorBuild(ctx, st.ID, st.Revision, "v3"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Executor(ctx, who, late); err == nil {
		t.Fatal("засчитана другая сборка")
	}
}
func TestExecutorNoProgressAndBudget(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "pause.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	who := ExecutorScope{"station", "project", "Pi"}
	for _, v := range []struct {
		budget        int
		state, reason string
	}{{1, ExecPaused, "Лимит"}, {4, ExecWaiting, "Нет прогресса"}} {
		st, e := db.Executor(ctx, who, ExecutorRequest{Operation: "create", Request: v.reason, Goal: "Цель", Checks: []string{"Поиск"}, Plan: ExecutorPlan{Budget: v.budget}})
		if e != nil {
			t.Fatal(e)
		}
		for i := 0; i < min(v.budget, 2); i++ {
			for _, op := range []string{"claim", "fail"} {
				st, e = db.Executor(ctx, who, ExecutorRequest{ID: st.ID, Revision: st.Revision, Operation: op, Session: "A", Result: "Ошибка", Evidence: "поиск", MaxTries: 5})
				if e != nil {
					t.Fatal(e)
				}
			}
		}
		if st.State != v.state || !strings.Contains(st.Reason, v.reason) || st.Run || st.Next != "" {
			t.Fatal(st)
		}
		if v.budget == 1 && db.ControlExecutor(ctx, st.ID, st.State, "resume") == nil {
			t.Fatal("бюджет обнулён")
		}
	}
}
