package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Внешние клиенты заменены вводом JSON-RPC. От stdio semaagent до SQLite работают
// настоящие программы. Бинарник задаётся только для одноразового тестового контейнера.
func TestExecutorStation(t *testing.T) {
	bin := os.Getenv("SEMA_TEST_STATION")
	if bin == "" {
		t.Skip("запускается на стенде вместе с бинарником semaagent")
	}
	n, remote, _ := wsSearchNode(t)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Second)
	defer cancel()
	home := t.TempDir()
	station := "test-station"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	sdCheck(t, err)
	address := listener.Addr().String()
	sdCheck(t, listener.Close())
	sdCheck(t, n.st.SetSetting("agents.listen", address))
	go func() { _ = n.eng.ServeAgents(ctx) }()
	code, err := n.eng.NewInvite(station, engine.RoleResident)
	sdCheck(t, err)
	cmd := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, bin, append([]string{"-home", home}, args...)...)
		c.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "TMPDIR=" + home}
		c.Dir = home
		return c
	}
	if err = cmd("-sema", n.URL, "-link", address, "-enroll", code).Run(); err != nil {
		t.Fatal("не удалось подключиться по приглашению", err)
	}
	project := t.TempDir()
	configureManagedTest(t, home, project)
	daemon := cmd("-daemon", "-link", address)
	daemon.Stderr = os.Stderr
	sdCheck(t, daemon.Start())
	defer func() { cancel(); _ = daemon.Wait() }()
	for {
		c, e := net.DialTimeout("unix", filepath.Join(home, "agent.sock"), time.Second)
		if e == nil {
			_ = c.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal("не появилась местная дверь")
		}
		time.Sleep(40 * time.Millisecond)
	}
	for i, client := range []string{"pi", "claude-code", "qwen-code", "codex-mcp-client", "cursor", "gemini-cli", "opencode"} {
		func() {
			c := cmd()
			const session = "b29794c9-2bb8-40d0-8891-57dcd3af2f72"
			c.Env = append(c.Env, "SEMA_EXECUTOR_SESSION_ID="+session)
			invokeStop := func(agent, external string) string {
				t.Helper()
				b, _ := json.Marshal(map[string]string{"hook_event_name": "Stop", "session_id": external, "cwd": home})
				h := cmd("-hook", "executor-stop", "-agent", agent)
				h.Env = c.Env
				h.Stdin = bytes.NewReader(b)
				out, err := h.Output()
				sdCheck(t, err)
				return strings.TrimSpace(string(out))
			}
			input, err := c.StdinPipe()
			sdCheck(t, err)
			output, err := c.StdoutPipe()
			sdCheck(t, err)
			sdCheck(t, c.Start())
			defer func() { _ = input.Close(); _ = c.Wait() }()
			enc, dec := json.NewEncoder(input), json.NewDecoder(output)
			id := 0
			rpc := func(method string, p any) json.RawMessage {
				t.Helper()
				id++
				sdCheck(t, enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": p}))
				var resp struct {
					ID     int
					Result json.RawMessage
					Error  any
				}
				sdCheck(t, dec.Decode(&resp))
				if resp.ID != id || resp.Error != nil {
					t.Fatalf("ответ %s: %v", method, resp.Error)
				}
				return resp.Result
			}
			rpc("initialize", map[string]any{"clientInfo": map[string]string{"name": client}})
			task := func(params map[string]any) (store.ExecutorStatus, string) {
				t.Helper()
				raw := rpc("tools/call", map[string]any{"name": "executor_task", "arguments": params})
				var res struct {
					IsError bool
					Content []struct{ Text string }
				}
				sdCheck(t, json.Unmarshal(raw, &res))
				if len(res.Content) != 1 {
					t.Fatal("нет результата MCP")
				}
				var st store.ExecutorStatus
				if res.IsError {
					return st, res.Content[0].Text
				}
				sdCheck(t, json.Unmarshal([]byte(res.Content[0].Text), &st))
				return st, ""
			}
			create := map[string]any{"operation": "create", "goal": "Почта", "checks": []string{"Поиск"}, "request": "test"}
			if i == 0 {
				create["checks"] = []string{"Макет", "Поиск"}
				create["plan"] = map[string]any{"build": "rev1", "budget": 6, "nodes": []map[string]any{
					{"role": "design", "model": "макет-локально"},
					{"role": "test", "model": "проверка-локально", "after": []int{1}, "component": "Поиск", "screens": []string{"Почта", "Файлы"}, "test": "TestSearch", "scenario": "Телефон"},
				}}
				for {
					_, why := task(create)
					if why == "станции не разрешены поручения. Проверьте раздел «Агенты»" {
						break
					}
					if why == "" || ctx.Err() != nil {
						t.Fatalf("ждали отказ до выдачи разрешения, получили %q", why)
					}
					time.Sleep(100 * time.Millisecond)
				}
				sdCheck(t, n.eng.AllowAgent(station, engine.CanExecutor, true))
			}
			st, why := task(create)
			if st.ID == 0 || st.Run || why != "" {
				t.Fatal("создание", why)
			}
			if again, _ := task(create); again.ID != st.ID {
				t.Fatal("повтор команды создал другую задачу")
			}
			change := func(op string) {
				t.Helper()
				st, why = task(map[string]any{"operation": op, "id": st.ID, "revision": st.Revision, "result": "Готово", "evidence": "320 px"})
				if why != "" {
					t.Fatal(op, why)
				}
			}
			change("claim")
			if !st.Run {
				t.Fatal("не получен шаг")
			}
			if i == 0 {
				change("pass")
				change("claim")
				if !st.Run || st.Current != 2 || st.Remaining != 4 || !strings.Contains(st.Brief, "UI/UX v5.0") {
					t.Fatal(st)
				}
				html := remote.request(t, n.Token, "/ui?screen=tasks", true, nil, 200)
				for _, want := range []string{"План поручения №", "макет-локально", "проверка-локально", "TestSearch", "Файлы", "rev1", "Готово", "assign_pause"} {
					if !strings.Contains(html, want) {
						t.Fatal("телефон не видит", want)
					}
				}
			}
			// Владелец управляет этим же поручением штатным действием экрана.
			for _, act := range []string{"pause", "resume"} {
				form := url.Values{"action": {"assign_" + act}, "target": {fmt.Sprint(st.ID)}, "screen": {"tasks"}}
				if i == 0 {
					remote.request(t, n.Owner, "/do", true, form, 403)
				}
				html := remote.request(t, n.Token, "/do", true, form, 200)
				if i == 0 && (!strings.Contains(html, "Готово") || !strings.Contains(html, "rev1")) {
					t.Fatal("не сохранён результат первого шага на телефоне")
				}
				if _, refused := task(map[string]any{"operation": "pass", "id": st.ID, "revision": st.Revision, "result": "Поздний ответ", "evidence": "старый ход"}); refused == "" {
					t.Fatal("принят старый ответ")
				}
				change("status")
				if (act == "pause" && st.State != store.ExecPaused) || (act == "resume" && st.State != store.ExecReady) || st.Run {
					t.Fatal(st)
				}
			}
			change("claim")
			change("fail")
			if st.State != store.ExecReady || st.Run || st.Current < 1 || st.Checks[st.Current-1].State != store.StepTodo {
				t.Fatal("не отправлено на доработку")
			}
			if i == 2 {
				change("claim")
				change("fail")
				if st.State != store.ExecWaiting || !strings.Contains(st.Reason, "Нет прогресса") {
					t.Fatal("ожидалось решение владельца", st)
				}
				form := url.Values{"action": {"assign_reply"}, "target": {fmt.Sprintf("%d~%d", st.ID, st.Revision)}, "screen": {"tasks"}, "answer": {"Измерить в альбомной ориентации"}}
				remote.request(t, n.Token, "/do", true, form, 200)
				change("status")
				if st.State != store.ExecReady || !strings.Contains(st.Next, "альбомной") {
					t.Fatal("вопрос не дошёл", st)
				}
				t.Log("Нет прогресса → ответ владельца с телефона → продолжение")
			}
			clientName := map[string]string{"codex-mcp-client": "Codex", "claude-code": "Claude Code"}[client]
			if clientName != "" {
				if invokeStop(clientName, "wrong") != "{}" {
					t.Fatal("чужой сеанс")
				}
				if result := invokeStop(clientName, session); !strings.Contains(result, `"decision":"block"`) || !strings.Contains(result, fmt.Sprint(st.ID)) {
					t.Fatal("нет продолжения", result)
				}
				if invokeStop(clientName, session) != "{}" {
					t.Fatal("повторное продолжение")
				}
				t.Log("Stop · одно продолжение", clientName)
				// A fresh pass/fail arms one Stop. A pause before delivery must win.
				change("claim")
				st, why = task(map[string]any{"operation": "fail", "id": st.ID, "revision": st.Revision, "result": "Проверена другая ширина", "evidence": "390 px"})
				if why != "" || st.State != store.ExecReady {
					t.Fatal("не допущена новая попытка", st, why)
				}

				body, err := json.Marshal(actionRequest{Action: "assign_pause", Screen: "tasks", Target: fmt.Sprint(st.ID)})
				sdCheck(t, err)
				wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(body), 200)
				if invokeStop(clientName, session) != "{}" {
					t.Fatal("Stop после паузы")
				}
				t.Log("Stop · пауза имеет приоритет", clientName)
				body, err = json.Marshal(actionRequest{Action: "assign_resume", Screen: "tasks", Target: fmt.Sprint(st.ID)})
				sdCheck(t, err)
				wsRequest(t, n.URL, n.Token, "POST", "/api/action", string(body), 200)
				change("status")
			}
			change("claim")
			change("pass")
			if clientName != "" && invokeStop(clientName, session) != "{}" {
				t.Fatal("продолжение после завершения")
			}
			if st.State != store.ExecDone || st.Run {
				t.Fatal("не завершено")
			}
			if i == 0 {
				if st.Current != 0 || st.Turns != 4 || st.Checks[0].Result == "" || st.Checks[1].Result == "" {
					t.Fatal(st)
				}
				t.Log("MCP → телефон → пауза → продолжение → повторная проверка, результат первого шага сохранён")
			}
			t.Logf("%s · %s", client, n.st.ExecutorLabel(st.ID))
		}()
	}
	items, err := n.st.Assignments(0, store.ExecDone)
	sdCheck(t, err)
	if len(items) != 7 {
		t.Fatal(fmt.Sprintf("ожидали семь независимых результатов, получено %d", len(items)))
	}
	if os.Getenv("SEMA_TEST_NATIVE") == "1" {
		for _, client := range []string{"claude", "codex"} {
			t.Run("console-"+client, func(t *testing.T) {
				dir := t.TempDir()
				proc := exec.CommandContext(ctx, "/usr/local/bin/node", "/fixture-console.cjs", client, home)
				proc.Dir = dir
				output, e := proc.CombinedOutput()
				if e != nil {
					t.Fatalf("клиент %s: %v\n%s", client, e, output)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "stop.log")); err != nil || string(b) != "block\nfinish\n" {
					t.Fatalf("Stop: %s %v", b, err)
				}
				done, e := n.st.Assignments(0, store.ExecDone)
				sdCheck(t, e)
				for _, a := range done {
					if a.Goal == "console-"+client && a.Turns == 2 && len(a.Steps) == 2 && a.Steps[1].State == store.StepDone {
						t.Log(client, "автономно, MCP и единственное продолжение через настоящий Stop")
						return
					}
				}
				t.Fatal("не достигнут второй результат")
			})
		}
		if t.Failed() {
			return
		}
	}
	checkManagedStation(t, n, remote, station, project)
}
