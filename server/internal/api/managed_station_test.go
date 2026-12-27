package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

var nativeTestClients = []struct{ adapter, client, model string }{
	{"claude", "Claude Code", "claude-sonnet-4-5"}, {"qwen", "Qwen Code", "qwen-test"}, {"codex", "Codex", "gpt-5.4"},
}

func configureManagedTest(t *testing.T, home, dir string) {
	t.Helper()
	digest := func(path string) string {
		b, e := os.ReadFile(path)
		sdCheck(t, e)
		return fmt.Sprintf("%x", sha256.Sum256(b))
	}
	var profiles []map[string]any
	add := func(label, client, adapter, cmd, model string, limit int) {
		profiles = append(profiles, map[string]any{"label": label, "client": client, "adapter": adapter, "folder": dir, "executable": cmd, "model": model, "sha256": digest(cmd), "maxTurns": limit, "timeoutSeconds": 20})
	}
	for i, c := range []string{"Pi", "Claude Code", "Qwen Code", "Codex", "Cursor", "Gemini CLI", "OpenCode"} {
		a := []string{"pi", "claude", "qwen", "codex", "stdio-v1", "stdio-v1", "stdio-v1"}[i]
		add(fmt.Sprintf("project-%d", i), c, a, "/fixture.cjs", "local", 4)
	}
	add("budget", "Pi", "pi", "/fixture.cjs", "local", 1)
	if os.Getenv("SEMA_TEST_PI") == "1" {
		add("real", "Pi", "pi", "/fixture-pi.cjs", "fixture/offline", 3)
	}
	if os.Getenv("SEMA_TEST_NATIVE") == "1" {
		for _, a := range nativeTestClients {
			add("real-"+a.adapter, a.client, a.adapter, "/fixture-native.cjs", a.model, 3)
		}
	}
	buf, e := json.Marshal(map[string]any{"version": 1, "rootSHA256": digest(filepath.Join(home, "root.pem")), "profiles": profiles})
	sdCheck(t, e)
	sdCheck(t, os.WriteFile(filepath.Join(home, "executors.json"), buf, 0600))
}

func checkManagedStation(t *testing.T, n *sdNode, r *sdRemote, station, dir string) {
	t.Helper()
	if len(n.eng.ManagedProfiles()) != 0 {
		t.Fatal("достаточно права только на MCP")
	}
	sdCheck(t, n.eng.AllowAgent(station, engine.CanManaged, true))
	profiles := map[string]engine.ManagedProfile{}
	native := os.Getenv("SEMA_TEST_NATIVE") == "1"
	count := 8
	if native {
		count += len(nativeTestClients)
	}
	if os.Getenv("SEMA_TEST_PI") == "1" {
		count++
	}
	wait := func(what string, fn func() bool) {
		t.Helper()
		end := time.Now().Add(22 * time.Second)
		for !fn() {
			if time.Now().After(end) {
				items, _ := n.st.Assignments(0, store.ExecWaiting, store.ExecPaused, store.ExecReady, store.ExecBusy)
				for _, a := range items {
					t.Log(a.Goal, a.State, a.Question, a.Turns)
				}
				if b, e := os.ReadFile(filepath.Join(dir, "real-pi.err")); e == nil {
					t.Log(string(b[:min(600, len(b))]))
				}
				t.Fatal(what, len(profiles))
			}
			time.Sleep(80 * time.Millisecond)
		}
	}
	wait("нет профилей", func() bool {
		for _, p := range n.eng.ManagedProfiles() {
			profiles[p.Label] = p
		}
		return len(profiles) == count
	})
	for _, phone := range []bool{false, true} {
		html := r.request(t, n.Token, "/ui?screen=tasks", phone, nil, 200)
		if !strings.Contains(html, `class="hint selection-note" for="fld-managed-task-profile"`) || !strings.Contains(html, "assign_managed") || !strings.Contains(html, "Qwen Code") || strings.Contains(html, dir) {
			t.Fatal("форма или изоляция путей", phone)
		}
	}
	send := func(label, goal, checks string) {
		t.Helper()
		raw, e := json.Marshal(actionRequest{Action: "assign_managed", Screen: "tasks", Target: "request-" + goal, Params: map[string]string{"consent": "true", "profile": profiles[label].Key, "goal": goal, "checks": checks}})
		sdCheck(t, e)
		wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(raw), 200)
	}
	file := func(name string) string { data, _ := os.ReadFile(filepath.Join(dir, name)); return string(data) }
	state := func(goal, state string) *store.Assignment {
		items, e := n.st.Assignments(0, state)
		sdCheck(t, e)
		for i := range items {
			if items[i].Goal == goal {
				return &items[i]
			}
		}
		return nil
	}
	form := url.Values{"action": {"assign_managed"}, "screen": {"tasks"}, "target": {"phone-run"}, "profile": {profiles["project-4"].Key}, "consent": {"true"}, "goal": {"phone-run"}, "checks": {"Дизайн | Макет\nРевью | Письмо"}, "budget": {"3"}, "build": {"v12"}}
	r.request(t, n.Owner, "/do", true, form, 403)
	for range 2 {
		r.request(t, n.Token, "/do", true, form, 200)
	}
	wait("телефон", func() bool { return state("phone-run", store.ExecDone) != nil })
	task := state("phone-run", store.ExecDone)
	plan, e := n.st.ExecutorPlan(task.ID)
	sdCheck(t, e)
	if plan.Build != "v12" || plan.Nodes[0].Role != "design" || plan.Nodes[1].Role != "review" || plan.Nodes[1].Model != "local" || plan.Budget != 3 || task.Turns != 2 || strings.Count(file("phone-run.jsonl"), "\n") != 2 {
		t.Fatal("повтор телефона", plan)
	}
	t.Log("Телефон · два POST, один запуск и два результата")
	for i := range 7 {
		key := fmt.Sprintf("project-%d", i)
		send(key, key, "320 px\nПК")
		send(key, key, "320 px\nПК")
	}
	if native {
		for _, a := range nativeTestClients {
			send("real-"+a.adapter, "native-"+a.adapter, "Первый\nВторой")
		}
	}
	send("budget", "limit", "Запрос")
	if os.Getenv("SEMA_TEST_PI") == "1" {
		send("real", "real", "Первый\nВторой")
	}
	for i := range 7 {
		key := fmt.Sprintf("project-%d", i)
		wait(key, func() bool { return state(key, store.ExecDone) != nil })
		if data := file(key + ".jsonl"); strings.Count(data, "\n") != 3 || !strings.Contains(data, "Исправить и проверить повторно") || state(key, store.ExecDone).Turns != 3 {
			t.Fatal("неверный повтор", key, data)
		}
		t.Log("managed", profiles[key].Client, "3 хода, один сеанс")
	}
	wait("лимит", func() bool { return state("limit", store.ExecPaused) != nil })
	if strings.Count(file("limit.jsonl"), "\n") != 1 {
		t.Fatal("превышен бюджет")
	}
	if os.Getenv("SEMA_TEST_PI") == "1" {
		wait("настоящий Pi", func() bool { return state("real", store.ExecDone) != nil })
		if file("real-pi.log") != "1\n2\n" {
			t.Fatal("утеряна история", file("real-pi.log"))
		}
		t.Log("Pi CLI и локальный провайдер: контекст первого хода сохранён")
	}
	if native {
		for _, a := range nativeTestClients {
			name := "native-" + a.adapter
			wait(name, func() bool { return state(name, store.ExecDone) != nil })
			if file(name+".log") != "false false\ntrue true\n" || state(name, store.ExecDone).Turns != 2 {
				t.Fatal("не подтверждён контекст", name, file(name+".log"))
			}
			t.Log(a.client, "CLI, два хода с сохранением контекста")
		}
	}
	send("project-2", "ask", "Доступ")
	send("project-4", "stop", "Прерывание")
	wait("старт процесса", func() bool { return file("stop.jsonl") != "" })
	a := state("stop", store.ExecBusy)
	if a == nil {
		t.Fatal("процесс не активен")
	}
	raw, e := json.Marshal(actionRequest{Action: "assign_pause", Screen: "tasks", Target: fmt.Sprint(a.ID)})
	sdCheck(t, e)
	wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(raw), 200)
	wait("вопрос", func() bool { return state("ask", store.ExecWaiting) != nil })
	time.Sleep(6 * time.Second)
	if state("stop", store.ExecPaused) == nil || file("late") != "" || strings.Count(file("ask.jsonl"), "\n") != 1 {
		t.Fatal("остановка не прервала цикл")
	}
	for _, item := range []struct{ goal, state string }{{"stop", store.ExecPaused}, {"ask", store.ExecWaiting}} {
		task := state(item.goal, item.state)
		_, revision, ok := n.st.ManagedBinding(task.ID)
		if !ok {
			t.Fatal("нет привязки")
		}
		body, e := json.Marshal(actionRequest{Action: "assign_managed_resume", Screen: "tasks", Target: fmt.Sprintf("%d~%d", task.ID, revision), Params: map[string]string{"answer": "Проверить локально"}})
		sdCheck(t, e)
		wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(body), 200)
		wait("продолжение "+item.goal, func() bool { return state(item.goal, store.ExecDone) != nil })
		if !strings.Contains(file(item.goal+".jsonl"), "Проверить локально") {
			t.Fatal("ответ не передан")
		}
	}
	send("project-1", "revoke", "Проверить")
	sdCheck(t, n.eng.AllowAgent(station, engine.CanManaged, false))
	if len(n.eng.ManagedProfiles()) != 0 || state("revoke", store.ExecPaused) == nil {
		t.Fatal("разрешение не отозвано")
	}
	t.Log("проверены вопрос, лимит, остановка процесса и отзыв")
}
