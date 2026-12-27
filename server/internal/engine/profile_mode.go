package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errAgentProfileData = errors.New("этот режим профиля не разрешает обмен содержимым через агента")

func (e *Engine) protectedProfile() bool {
	return e.store != nil && e.store.ProfileMode() != store.ProfileNormal
}

func (e *Engine) profileModelContext(ctx context.Context) context.Context {
	return llm.WithLocalModels(ctx, e.protectedProfile)
}

func agentReplyContainsProfile(method string) bool {
	can, _, _ := strings.Cut(method, ".")
	return can == CanMemory || can == CanExecutor || method == CanNotify+".лента"
}

func (e *Engine) modelOnLoopback(name string) bool {
	d, ok := e.provider(name).(*gate)
	return ok && llm.ProviderOnLoopback(d.Provider)
}
