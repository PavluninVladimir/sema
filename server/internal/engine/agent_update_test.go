package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Обновление агентов на поддельном агенте: сведения после знакомства,
// карточка в режиме «по кнопке», установка сама в режиме «сам», закрытие
// карточки после возвращения с новой версией, тревога по неудаче.

// updAgent — что поддельный агент знает об обновлении и что его просили.
type updAgent struct {
	mu      sync.Mutex
	info    AgentUpdateInfo
	asked   []string
	refuse  string // «обновление.*» отвечает ошибкой
	answers int
}

func (u *updAgent) set(f func(*AgentUpdateInfo)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f(&u.info)
}

func (u *updAgent) installs() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.asked...)
}

func (u *updAgent) handle(method string, params json.RawMessage) any {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.answers++
	if u.refuse != "" {
		return fakeRPCError(u.refuse)
	}
	if method == "обновление.поставить" {
		var p struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(params, &p)
		u.asked = append(u.asked, p.Version)
	}
	return u.info
}

func updateAgent(t *testing.T, e *Engine, name string, u *updAgent) *fakeAgent {
	t.Helper()
	a := dialAgent(t, e, name, []string{"код"})
	a.update.Store(u.handle)
	waitLink(t, e, name)
	// вызовы складываются в канал на восемь мест: читаем, чтобы агент не встал
	go func() {
		for range a.calls {
		}
	}()
	return a
}

func (a *fakeAgent) hello(t *testing.T, version string) {
	t.Helper()
	out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "hello",
		"params": map[string]any{"can": []string{"код"}, "role": RoleResident, "version": version}})
	if _, err := fmt.Fprintf(a.conn, "Content-Length: %d\r\n\r\n%s", len(out), out); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("не дождались: %s", what)
}

func openUpdate(st *store.Store, name string) (*store.Notification, bool) {
	return st.OpenNotificationByKey(agentUpdateKey(name))
}

func hasAction(n *store.Notification, op string) bool {
	for _, a := range n.Actions {
		if a.Op == op {
			return true
		}
	}
	return false
}

func TestAgentUpdateByButton(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	u := &updAgent{info: AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true, Via: "request",
		Page: "https://github.com/o/r/releases/tag/1.0.5"}}
	a := updateAgent(t, e, "мак", u)
	a.hello(t, "1.0.3")

	eventually(t, "карточка «вышла 1.0.5»", func() bool {
		n, ok := openUpdate(st, "мак")
		return ok && strings.Contains(n.Title, "1.0.5") && hasAction(n, "agent_update")
	})
	if ag, _ := st.Agent("мак"); ag.Version != "1.0.3" {
		t.Fatalf("версия из знакомства не записана: %q", ag.Version)
	}
	if got := u.installs(); len(got) != 0 {
		t.Fatalf("в режиме «по кнопке» поставили без кнопки: %v", got)
	}
	// почасовой проход той же версией человека не будит заново
	before, _ := openUpdate(st, "мак")
	e.agentUpdatesPass(context.Background())
	if after, _ := openUpdate(st, "мак"); after.ID != before.ID {
		t.Fatal("та же версия завела карточку заново")
	}

	n, _ := openUpdate(st, "мак")
	for i, act := range n.Actions {
		if act.Op == "agent_update" {
			if err := e.NotifyDecide(context.Background(), n.ID, i, "человек"); err != nil {
				t.Fatalf("кнопка «Обновить»: %v", err)
			}
		}
	}
	if got := u.installs(); len(got) != 1 || got[0] != "1.0.5" {
		t.Fatalf("агента попросили не о том: %v", got)
	}
	if ag, _ := st.Agent("мак"); ag.UpdateAsked != "1.0.5" {
		t.Fatalf("просьба не запомнена: %+v", ag)
	}
	if n, _ := openUpdate(st, "мак"); hasAction(n, "agent_update") || !strings.Contains(n.Title, "ставит") {
		t.Fatalf("пока ставится, карточка должна говорить «ставит» и без кнопки: %+v", n)
	}

	// агент вернулся с новой версией — карточка закрыта, просьба снята
	u.set(func(in *AgentUpdateInfo) { in.Version, in.Newer = "1.0.5", false })
	a.hello(t, "1.0.5")
	eventually(t, "карточка закрыта после возвращения", func() bool {
		_, open := openUpdate(st, "мак")
		ag, _ := st.Agent("мак")
		return !open && ag.Version == "1.0.5" && ag.UpdateAsked == ""
	})
	uses, _ := st.AgentLog("мак", 50)
	found := false
	for _, l := range uses {
		if strings.Contains(l.Detail, "обновился 1.0.3 → 1.0.5") {
			found = true
		}
	}
	if !found {
		t.Fatal("в журнале агента нет строки «обновился»")
	}
}

func TestAgentUpdateAutoAndFailure(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	u := &updAgent{info: AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true, Via: "launchd:x"}}
	a := updateAgent(t, e, "мак", u)
	if err := e.SetAgentUpdateMode("мак", AgentUpdateAuto, "человек"); err != nil {
		t.Fatal(err)
	}
	a.hello(t, "1.0.3")
	eventually(t, "установка сама", func() bool { return len(u.installs()) == 1 })

	// новая версия не поднялась, агент вернул прежнюю — тревога, и
	// режим «сам» тот же номер больше не просит
	u.set(func(in *AgentUpdateInfo) {
		in.Result = &AgentUpdateResult{Version: "1.0.5", From: "1.0.3", OK: false, Why: "новая версия не поднялась, вернул 1.0.3", At: time.Now()}
	})
	e.agentUpdatesPass(context.Background())
	n, ok := openUpdate(st, "мак")
	if !ok || n.Level != "alert" || !strings.Contains(n.Summary, "не поднялась") {
		t.Fatalf("неудача не подняла тревогу: %+v", n)
	}
	e.agentUpdatesPass(context.Background())
	if got := u.installs(); len(got) != 1 {
		t.Fatalf("режим «сам» повторил неудавшийся номер: %v", got)
	}
	// вышел следующий выпуск — его режим «сам» ставит
	u.set(func(in *AgentUpdateInfo) { in.Latest = "1.0.6" })
	e.agentUpdatesPass(context.Background())
	if got := u.installs(); len(got) != 2 || got[1] != "1.0.6" {
		t.Fatalf("новый выпуск после неудачи не поставлен: %v", got)
	}
}

func TestAgentUpdateWithoutWay(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	u := &updAgent{info: AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true}}
	a := updateAgent(t, e, "мак", u)
	if err := e.SetAgentUpdateMode("мак", AgentUpdateAuto, "человек"); err != nil {
		t.Fatal(err)
	}
	a.hello(t, "1.0.3")
	eventually(t, "карточка без кнопки", func() bool {
		n, ok := openUpdate(st, "мак")
		return ok && !hasAction(n, "agent_update")
	})
	if err := e.InstallAgentUpdate(context.Background(), "мак", "человек"); err == nil || !strings.Contains(err.Error(), "-update-via") {
		t.Fatalf("без способа установки ждали отказ с подсказкой: %v", err)
	}
	if len(u.installs()) != 0 {
		t.Fatal("без способа установки агента всё равно попросили")
	}
}

func TestAgentUpdateOldAgent(t *testing.T) {
	e, _ := newTestEngine(t, "", nil)
	u := &updAgent{refuse: "агент не умеет обновление.сведения"}
	a := updateAgent(t, e, "мак", u)
	a.hello(t, "")
	eventually(t, "сведения записаны", func() bool { _, ok := e.AgentUpdate("мак"); return ok })
	in, _ := e.AgentUpdate("мак")
	if !in.Unsupported {
		t.Fatalf("старый агент не опознан: %+v", in)
	}
	if err := e.InstallAgentUpdate(context.Background(), "мак", "человек"); err == nil || !strings.Contains(err.Error(), "руками") {
		t.Fatalf("старому агенту ждали «ставится руками»: %v", err)
	}
}

func TestAgentUpdateStuckRequest(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	u := &updAgent{info: AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true, Via: "request"}}
	updateAgent(t, e, "мак", u)
	if err := st.SetAgentVersion("мак", "1.0.3"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentUpdateAsked("мак", "1.0.5", time.Now().Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	e.agentUpdatesPass(context.Background())
	n, ok := openUpdate(st, "мак")
	if !ok || n.Level != "warn" || !strings.Contains(n.Summary, "установщик") {
		t.Fatalf("лежащая просьба не названа: %+v", n)
	}
	if len(u.installs()) != 0 {
		t.Fatal("лежащую просьбу повторили")
	}
}

func TestInviteCarriesUpdateMode(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	if _, err := e.NewInviteMode("мак", RoleResident, "куда-нибудь"); err == nil {
		t.Fatal("непонятный режим принят")
	}
	dialAgentWith(t, e, "мак", []string{"код"}, AgentUpdateAuto)
	ag, _ := st.Agent("мак")
	if AgentUpdateMode(ag) != AgentUpdateAuto {
		t.Fatalf("режим из приглашения не дошёл: %q", ag.UpdateMode)
	}
}
