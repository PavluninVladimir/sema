package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWorkspaceExecutorControls(t *testing.T) {
	n, r, _ := wsSearchNode(t)
	scope := store.ExecutorScope{Station: "fixture", Project: "project", Client: "Pi"}
	st, err := n.st.Executor(t.Context(), scope, store.ExecutorRequest{Operation: "create", Request: "ui-1", Goal: "Проверить поиск на телефоне", Checks: []string{"Найти письмо", "Проверить ширину поиска"}})
	sdCheck(t, err)
	id := strconv.FormatInt(st.ID, 10)
	for _, phone := range []bool{false, true} {
		html := r.request(t, n.Token, "/ui?screen=tasks", phone, nil, 200)
		if !strings.Contains(html, "Проверить поиск на телефоне") || !strings.Contains(html, "Pi · №"+id) || !strings.Contains(html, "assign_pause") {
			t.Fatal("нет поручения или остановки", phone)
		}
	}
	for _, act := range []struct{ name, state string }{{"assign_pause", store.ExecPaused}, {"assign_resume", store.ExecReady}, {"assign_cancel", store.ExecCancelled}} {
		raw, err := json.Marshal(actionRequest{Action: act.name, Screen: "tasks", Target: id})
		sdCheck(t, err)
		wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(raw), 200)
		got, err := n.st.Executor(t.Context(), scope, store.ExecutorRequest{Operation: "status", ID: st.ID})
		sdCheck(t, err)
		if got.State != act.state || got.Run {
			t.Fatalf("%s: %+v", act.name, got)
		}
	}
}
