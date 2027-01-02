package engine

import "github.com/PavluninVladimir/sema/server/internal/store"

// ResetSpacePermissions сбрасывает права только текущего пространства.
// Никаких запросов к удалённой Сёме при этом не отправляется.
func (e *Engine) ResetSpacePermissions() error {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	e.modelControl.mu.Lock()
	defer e.modelControl.mu.Unlock()
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	agents, err := e.store.Agents()
	if err != nil {
		return err
	}
	// Не дать отложенной инициализации поверх сброса вернуть прежнюю аренду.
	_ = e.lease()
	if err = e.Federation().ResetSpacePermissions(); err != nil {
		return err
	}
	e.profileBackend.epoch++
	e.setActiveProfileLocked("")
	e.modelControl.state.Store(&modelLease{Mode: "local"})
	e.modelControl.notice.Store(nil)
	e.mailControl.notices.Clear()
	clear(e.mailControl.offers)
	for _, a := range agents {
		if AgentRole(a) == RoleGateway {
			continue
		}
		e.stopLinkedExecutors(a.Name, a.Fingerprint)
		e.store.LogAgent(store.AgentUse{Agent: a.Name, What: "права", OK: true, Detail: "Владелец отозвал все права агентов пространства"})
	}
	return nil
}
