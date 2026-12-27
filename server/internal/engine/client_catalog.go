package engine

import (
	"context"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"strings"
)

// RefreshClientModels reads the installed program only on an explicit
// connection or refresh. No provider secrets or model prompts are involved.
func (e *Engine) RefreshClientModels(ctx context.Context, cmd string) (int, error) {
	ids, err := llm.ClientModels(e.profileModelContext(ctx), cmd)
	if err != nil {
		return 0, err
	}
	list, err := e.userModelsE()
	if err != nil {
		return 0, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	used := e.removedModels()
	for _, name := range e.ProviderNames() {
		used[name] = true
	}
	for i, m := range list {
		used[m.Name] = true
		if m.Type != "cli" || m.BaseURL != cmd {
			continue
		}
		// Keep the old default runnable for existing assignments. Do not silently
		// switch a role to the first model advertised by the client.
		list[i].ClientMissing = m.Model != cmd && !wanted[m.Model]
		delete(wanted, m.Model)
	}
	added := map[string]llm.Provider{}
	for _, id := range ids {
		if !wanted[id] {
			continue
		}
		delete(wanted, id)
		name := id
		if name == "new" || strings.HasPrefix(name, "provider:") || used[name] {
			name = fmt.Sprintf("%s [%s]", id, cmd)
			for suffix := 2; used[name]; suffix++ {
				name = fmt.Sprintf("%s [%s %d]", id, cmd, suffix)
			}
		}
		used[name] = true
		m := ModelConf{Name: name, Type: "cli", BaseURL: cmd, Model: id}
		client, err := e.buildModel(m)
		if err != nil {
			return 0, err
		}
		added[name] = client
		list = append(list, m)
	}
	if err := e.saveUserModels(list); err != nil {
		return 0, err
	}
	for name, provider := range added {
		e.setProvider(name, provider)
	}
	return len(ids), nil
}
