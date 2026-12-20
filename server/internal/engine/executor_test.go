package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestExecutorAgentAccess(t *testing.T) {
	e, st := newTestEngine(t, "модель", &fakeProvider{answer: "нет"})
	a := &store.Agent{Name: "станция", Fingerprint: "aa", State: store.AgentOK, Can: []string{"код", CanMemory, CanExecutor}, Allowed: []string{CanMemory}}
	save := func() {
		t.Helper()
		if err := st.SaveAgent(a); err != nil {
			t.Fatal(err)
		}
	}
	save()
	req := store.ExecutorRequest{Operation: "create", Request: "plan", Goal: "Почта", Checks: []string{"Проверка"}, Path: "/demo", Client: "Pi"}
	call := func(want bool) store.ExecutorStatus {
		t.Helper()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		v, err := e.handleAgentAsk(t.Context(), a.Name, "поручения.v1", body)
		if (err == nil) != want {
			t.Fatalf("доступ %t, ответ %v, ошибка %v", want, v, err)
		}
		if !want {
			return store.ExecutorStatus{}
		}
		return v.(store.ExecutorStatus)
	}
	call(false)
	a.Allowed = []string{CanExecutor}
	a.Role = RoleGateway
	save()
	call(false)
	a.Role = RoleResident
	save()
	req.Client = "Unknown"
	call(false)
	for _, client := range []string{"Pi", "Claude Code", "Qwen Code", "Codex", "Cursor", "Gemini CLI", "OpenCode"} {
		req.Client = client
		s := call(true)
		if s.Run || s.ID <= 0 || s.Next != "Проверка" {
			t.Fatal(s)
		}
		if got := call(true); got.ID != s.ID {
			t.Fatal(got)
		}
	}
	s := call(true)
	req = store.ExecutorRequest{Operation: "status", ID: s.ID, Client: "Pi", Path: "/demo"}
	call(false)
	req.Client = "Другой клиент"
	call(false)
	req.Client = "OpenCode"
	req.Path = "/elsewhere"
	call(false)
	req.Path = "/demo"
	call(true)
	a.Fingerprint = "bb"
	save()
	call(false)
	a.Fingerprint = "aa"
	a.Allowed = nil
	save()
	call(false)
	a.Allowed = []string{CanExecutor}
	save()
	for _, v := range []string{`{"operation":"status","client":"Pi","path":"/demo","shell":"unexpected"}`, strings.Repeat("x", 70000)} {
		if _, err := e.handleAgentAsk(t.Context(), a.Name, "поручения.v1", json.RawMessage(v)); err == nil {
			t.Fatal("приняты лишние поля")
		}
	}
	if _, err := e.handleAgentAsk(t.Context(), a.Name, "поручения.v2", json.RawMessage("{}")); err == nil {
		t.Fatal("принята неизвестная версия")
	}
}
