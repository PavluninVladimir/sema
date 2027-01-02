package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// От агента принимаем только приглашение. Обе сверки отпечатков остаются
// за владельцами. Здесь нет подтверждения, выдачи прав или синхронизации.
func (e *Engine) receiveSpaceInvite(ctx context.Context, agent string, raw json.RawMessage) (any, error) {
	if !e.FederationOn() || e.protectedProfile() || !e.AgentAllowed(agent, "обмен") || len(raw) > 8192 {
		return nil, store.ErrFederation
	}
	a, ok := e.store.Agent(agent)
	if !ok || AgentRole(a) != RoleResident {
		return nil, store.ErrFederation
	}
	var req struct {
		From string `json:"from"`
		Code string `json:"code"`
	}
	if store.Strict(raw, &req, 4) != nil || len(req.Code) > 4096 {
		return nil, store.ErrFederation
	}
	data, err := base64.RawURLEncoding.DecodeString(req.Code)
	var invite store.FedInvite
	if err != nil || store.Strict(data, &invite, 8) != nil || req.From == "" || invite.Node.Address != req.From {
		return nil, store.ErrFederation
	}
	f := e.Federation()
	me, err := f.Identity()
	if err != nil || me.Address == req.From {
		return nil, store.ErrFederation
	}
	if _, err = f.Join(ctx, agent, req.Code); err != nil {
		return nil, store.ErrFederation
	}
	return map[string]any{"joined": true, "id": me.ID}, nil
}
