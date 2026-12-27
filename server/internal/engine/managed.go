package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const CanManaged = "запуск исполнителей"

// v1 heartbeat interval is 1 s during execution, 3 s while idle.
const managedLease = 15 * time.Second

type ManagedProfile struct {
	Key, Station, Label, Client, Model string
	Limit                              int
}
type managedOffer struct {
	ManagedProfile
	scope   store.ExecutorScope
	session string
	until   time.Time
}
type managedMessage struct {
	Binding, Session, Label, Client, Model, Operation string
	Limit                                             int
	ID, Revision                                      int64
	Result, Evidence                                  string
}

var ErrManagedSecret = errors.New("обнаружен возможный секрет. Уберите его из задания и повторите")
var errManaged = errors.New("профиль или ход недоступен. Проверьте подключение и разрешения станции")

func managedText(v string, n int) bool {
	return strings.TrimSpace(v) != "" && len(v) <= n && strings.IndexFunc(v, unicode.IsControl) < 0
}

// e.agentMu serialises registration, claims, revocation and expiry.
func (e *Engine) removeManaged(name string) {
	for k, p := range e.managed {
		if p.Station == name {
			delete(e.managed, k)
			_ = e.store.InterruptManaged(p.scope)
		}
	}
}

func (e *Engine) expireManaged(p *managedOffer) {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	if e.managed[p.Key] != p {
		return
	}
	if left := time.Until(p.until); left > 0 {
		time.AfterFunc(left, func() { e.expireManaged(p) })
		return
	}
	delete(e.managed, p.Key)
	_ = e.store.InterruptManaged(p.scope)
}

func (e *Engine) managedAsk(ctx context.Context, agent, fp string, raw []byte) (any, error) {
	var m managedMessage
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > 32<<10 || d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF ||
		!managedText(m.Session, 128) || !managedText(m.Binding, 128) || !managedText(m.Model, 120) || !managedText(m.Label, 120) || m.Limit < 1 || m.Limit > 1000 || len(m.Result) > 4096 || len(m.Evidence) > 4096 {
		return nil, errManaged
	}
	switch m.Client {
	case "Pi", "Claude Code", "Qwen Code", "Codex", "Cursor", "Gemini CLI", "OpenCode":
	default:
		return nil, errManaged
	}
	key := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q/%q/%q/%q/%q/%d", fp, m.Binding, m.Label, m.Client, m.Model, m.Limit)))
	p := e.managed[key]
	if p == nil || time.Now().After(p.until) || p.session != m.Session {
		if m.Operation != "poll" {
			return nil, errManaged
		}
		if p != nil && time.Now().Before(p.until) {
			return nil, errManaged
		}
		if e.managed == nil {
			e.managed = make(map[string]*managedOffer)
		}
		count := 0
		for _, o := range e.managed {
			if o.Station == agent {
				count++
			}
		}
		if p == nil && count >= 32 {
			return nil, errManaged
		}
		p = &managedOffer{ManagedProfile: ManagedProfile{key, agent, m.Label, m.Client, m.Model, m.Limit}, session: m.Session,
			scope: store.ExecutorScope{Station: fp, Project: "managed/" + key, Client: m.Client}}
		if err := e.store.InterruptManaged(p.scope); err != nil {
			return nil, err
		}
		e.managed[key] = p
		time.AfterFunc(managedLease, func() { e.expireManaged(p) })
	}
	p.until = time.Now().Add(managedLease)
	switch m.Operation {
	case "poll":
		return e.store.ManagedNext(ctx, p.scope, m.Session, m.Limit)
	case "watch":
		s, err := e.store.Executor(ctx, p.scope, store.ExecutorRequest{ID: m.ID, Operation: "status"})
		if err != nil {
			return nil, errManaged
		}
		return store.ExecutorStatus{ID: s.ID, Revision: s.Revision, State: s.State}, nil
	case "pass", "fail", "ask", "pause":
		if e.secretMask(m.Result+"\n"+m.Evidence) != "" {
			m.Operation, m.Result, m.Evidence = "pause", "Ответ содержит возможный секрет. Проверьте его на станции.", ""
		}
		return e.store.Executor(ctx, p.scope, store.ExecutorRequest{Session: m.Session, ID: m.ID, Revision: m.Revision, Operation: m.Operation, Result: m.Result, Evidence: m.Evidence, MaxTries: e.AssignLimits().StepTurns})
	}
	return nil, errManaged
}

func (e *Engine) validManaged(p *managedOffer) bool {
	if p == nil || time.Now().After(p.until) {
		return false
	}
	a, ok := e.store.Agent(p.Station)
	return ok && a.State == store.AgentOK && AgentRole(a) == RoleResident && a.Fingerprint == p.scope.Station &&
		slices.Contains(a.Can, CanManaged) && slices.Contains(a.Allowed, CanManaged) && slices.Contains(a.Can, CanExecutor) && slices.Contains(a.Allowed, CanExecutor)
}

func (e *Engine) ManagedProfiles() []ManagedProfile {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	var result []ManagedProfile
	for _, p := range e.managed {
		if e.validManaged(p) {
			result = append(result, p.ManagedProfile)
		}
	}
	slices.SortFunc(result, func(a, b ManagedProfile) int { return strings.Compare(a.Key, b.Key) })
	return result
}

// StartManaged is called only by a signed owner action. The resident cannot create
// a runnable managed assignment through the interactive MCP endpoint.
func (e *Engine) StartManaged(ctx context.Context, key, request, goal, criteria string) (store.ExecutorStatus, error) {
	return e.StartManagedPlan(ctx, key, request, goal, criteria, "", 0)
}

func (e *Engine) ChangeExecutorBuild(ctx context.Context, id, rev int64, build string) error {
	if e.secretMask(build) != "" {
		return ErrManagedSecret
	}
	return e.store.ChangeExecutorBuild(ctx, id, rev, strings.TrimSpace(build))
}

func (e *Engine) StartManagedPlan(ctx context.Context, key, request, goal, criteria, build string, budget int) (store.ExecutorStatus, error) {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	if e.protectedProfile() {
		return store.ExecutorStatus{}, errAgentProfileData
	}
	p := e.managed[key]
	if !e.validManaged(p) {
		return store.ExecutorStatus{}, errManaged
	}
	if len(goal) > 512 || len(criteria) > 64<<10 {
		return store.ExecutorStatus{}, errors.New("сократите цель или список проверок")
	}
	if e.secretMask(goal+"\n"+criteria+"\n"+build) != "" {
		return store.ExecutorStatus{}, ErrManagedSecret
	}
	limits := e.AssignLimits()
	var checks []string
	plan := store.ExecutorPlan{Budget: budget, Build: strings.TrimSpace(build)}
	roles := map[string]string{"дизайн": "design", "разработка": "implement", "проверка": "test", "ревью": "review", "исправление": "fix"}
	for _, line := range strings.Split(criteria, "\n") {
		if len(checks) > limits.MaxSteps {
			break
		}
		if v := strings.TrimSpace(line); v != "" {
			if !managedText(v, 512) {
				return store.ExecutorStatus{}, errors.New("сократите каждый критерий до 512 байт")
			}
			node := store.ExecutorNode{Role: "test", Model: p.Model}
			if head, tail, ok := strings.Cut(v, "|"); ok {
				if role, known := roles[strings.ToLower(strings.TrimSpace(head))]; known {
					node.Role = role
					v = strings.TrimSpace(tail)
					if v == "" {
						return store.ExecutorStatus{}, errors.New("укажите критерий после роли")
					}
				}
			}
			if len(checks) > 0 {
				node.After = []int{len(checks)}
			}
			plan.Nodes = append(plan.Nodes, node)
			checks = append(checks, v)
		}
	}
	goal = strings.TrimSpace(goal)
	if !managedText(request, 128) || !managedText(goal, 512) || len(checks) == 0 || len(checks) > limits.MaxSteps || len(checks) > p.Limit {
		return store.ExecutorStatus{}, fmt.Errorf("укажите цель и от 1 до %d проверок, каждую с новой строки", min(p.Limit, limits.MaxSteps))
	}
	return e.store.Executor(ctx, p.scope, store.ExecutorRequest{Operation: "create", Request: request, Goal: goal, Checks: checks, Confirm: limits.Confirm, Plan: plan, MaxTurns: p.Limit})
}

func (e *Engine) ResumeManaged(ctx context.Context, id, revision int64, answer string) error {
	return e.ResumeExecutor(ctx, id, revision, answer, true)
}
func (e *Engine) ResumeExecutor(ctx context.Context, id, revision int64, answer string, managed bool) error {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	key, current, ok := e.store.ManagedBinding(id)
	p := e.managed[key]
	if ok != managed || revision != current || managed && !e.validManaged(p) {
		return errManaged
	}
	a, ok := e.store.Assignment(id)
	if !ok {
		return errManaged
	}
	if !managed && (a.State != store.ExecWaiting || a.Question == "") {
		return errManaged
	}
	if managed && a.Turns >= p.Limit {
		return errors.New("лимит ходов исчерпан, проверьте результаты перед новым поручением")
	}
	answer = strings.TrimSpace(answer)
	if answer != "" && !managedText(answer, 512) {
		return errors.New("сократите ответ до одной строки и 512 байт")
	}
	if e.secretMask(answer) != "" {
		return ErrManagedSecret
	}
	if a.State == store.ExecWaiting && a.Question != "" && answer == "" {
		return errors.New("введите ответ для исполнителя")
	}
	return e.store.ResumeManaged(ctx, id, revision, a.State, answer)
}
