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
	"unicode"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const CanExecutor = "поручения"

type executorLinkKey struct{}

func (e *Engine) executorAsk(ctx context.Context, agent, method string, raw json.RawMessage) (any, error) {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	if e.protectedProfile() {
		return nil, errAgentProfileData
	}
	a, ok := e.store.Agent(agent)
	if !ok || a.State != store.AgentOK || AgentRole(a) != RoleResident || a.Fingerprint == "" || !slices.Contains(a.Can, CanExecutor) || !slices.Contains(a.Allowed, CanExecutor) {
		return nil, errors.New("станции не разрешены поручения. Проверьте раздел «Агенты»")
	}
	if source, ok := ctx.Value(executorLinkKey{}).(*link); ok {
		e.linkMu.Lock()
		current := e.links[agent]
		e.linkMu.Unlock()
		if current == nil || source != current || current.fingerprint != a.Fingerprint {
			return nil, errors.New("подключение станции изменилось")
		}
	}
	if method == CanExecutor+".managed.v1" {
		if !slices.Contains(a.Can, CanManaged) || !slices.Contains(a.Allowed, CanManaged) {
			return nil, errors.New("управляемый запуск не разрешён")
		}
		return e.managedAsk(ctx, agent, a.Fingerprint, raw)
	}
	bad := errors.New("проверьте параметры поручения и версию протокола")
	if method != CanExecutor+".v1" || len(raw) > 64<<10 {
		return nil, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var req store.ExecutorRequest
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return nil, bad
	}
	valid := func(s string, n int) bool {
		return strings.TrimSpace(s) != "" && len(s) <= n && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	if !valid(req.Client, 96) || !valid(req.Path, 4096) || len(req.Result) > 4096 || len(req.Evidence) > 4096 {
		return nil, bad
	}
	// Список понимаемых адаптеров версии 1. Имя не заменяет проверку станции.
	switch req.Client {
	case "Pi", "Claude Code", "Qwen Code", "Codex", "Cursor", "Gemini CLI", "OpenCode":
	default:
		return nil, errors.New("для этого клиента нет адаптера поручений")
	}
	if req.Operation == "create" {
		if !valid(req.Request, 128) || !valid(req.Goal, 512) || len(req.Checks) < 1 || len(req.Checks) > e.store.SettingInt(assignMaxStepsDef) {
			return nil, bad
		}
		for _, step := range req.Checks {
			if !valid(step, 512) {
				return nil, bad
			}
		}
	}
	if req.Operation != "create" && req.Operation != "status" && !valid(req.Session, 128) {
		return nil, bad
	}
	if req.Operation == "create" || req.Result != "" || req.Evidence != "" {
		meta, _ := json.Marshal(req.Plan)
		if e.secretMask(strings.Join([]string{req.Request, req.Goal, strings.Join(req.Checks, "\n"), string(meta), req.Result, req.Evidence}, "\n")) != "" {
			return nil, ErrManagedSecret
		}
	}
	limits := e.AssignLimits()
	req.MaxTurns = limits.MaxSteps * limits.StepTurns
	req.MaxTries = limits.StepTurns
	req.Confirm = limits.Confirm
	scope := store.ExecutorScope{Station: a.Fingerprint, Project: fmt.Sprintf("%x", sha256.Sum256([]byte(req.Path))), Client: req.Client}
	status, err := e.store.Executor(ctx, scope, req)
	if err != nil {
		return nil, err
	}
	return status, nil
}
