package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestExecutorBuildControls(t *testing.T) {
	n, r, _ := wsSearchNode(t)
	scope := store.ExecutorScope{Station: "fixture", Project: "project", Client: "Pi"}
	st, err := n.st.Executor(t.Context(), scope, store.ExecutorRequest{
		Operation: "create", Request: "graph", Goal: "Поиск", Checks: []string{"Ширина"},
		Plan: store.ExecutorPlan{Build: "v1", Budget: 3},
	})
	sdCheck(t, err)
	payload := func(build string) string {
		t.Helper()
		raw, err := json.Marshal(actionRequest{Action: "assign_build", Screen: "tasks", Target: fmt.Sprintf("%d~%d", st.ID, st.Revision), Params: map[string]string{"value": build}})
		sdCheck(t, err)
		return string(raw)
	}
	wsRequest(t, n.URL, n.Owner, "POST", "/api/action", payload("запрещено"), 403)
	wsRequest(t, n.URL, n.Token, "POST", "/api/action", payload("v2"), 200)
	// В другом окне осталась предыдущая версия. Оно не может затереть новую.
	conflict := wsRequest(t, n.URL, n.Token, "POST", "/api/action", payload("v3"), 409)
	if !strings.Contains(conflict, "обновите") {
		t.Fatalf("в ответе нет подсказки для второго окна: %s", conflict)
	}
	got, err := n.st.Executor(t.Context(), scope, store.ExecutorRequest{Operation: "status", ID: st.ID})
	sdCheck(t, err)
	if got.State != store.ExecPaused || got.Plan.Build != "v2" || got.Revision <= st.Revision || got.Remaining != 3 || got.Run {
		t.Fatalf("смена сборки: %+v", got)
	}
	for _, phone := range []bool{false, true} {
		html := r.request(t, n.Token, "/ui?screen=tasks", phone, nil, 200)
		if !strings.Contains(html, "сборка v2") || !strings.Contains(html, "assign_resume") {
			t.Fatalf("нет актуальной сборки и продолжения, телефон=%v", phone)
		}
	}
}
