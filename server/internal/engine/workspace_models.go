package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

type WorkspaceModelOffer struct {
	Profile string `json:"profile"`
	Label   string `json:"label"`
	Model   string `json:"model"`
}

type WorkspaceModelView struct {
	Profile string `json:"profile"`
	Label   string `json:"label"`
	Trusted bool   `json:"trusted"`
}

// Идентификатор для сравнения с действующим справочником. Секреты и
// тарифы в него не входят. Смена конечной точки требует повторной выдачи.
func deploymentID(space string, c ModelConf) string {
	raw, _ := json.Marshal([]any{space, c.Name, c.Type, c.Model, hostAlias(c.BaseURL), c.Trusted})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (e *Engine) PublishWorkspaceModels(t *store.APIToken, space, account string, offers []WorkspaceModelOffer) error {
	m, err := e.store.WorkspaceSelf(t)
	if err != nil || m.Workspace != space || m.Role != workspace.Owner || offers == nil {
		return store.ErrWorkspaceAccess
	}
	choices := make([]store.WorkspaceModel, 0, len(offers))
	// Очистить выдачу можно, даже если локальный справочник повреждён.
	if len(offers) > 0 {
		list, idx, err := e.modelsShared()
		if err != nil {
			return err
		}
		for _, o := range offers {
			i, ok := idx[o.Model]
			if !ok || list[i].Type == "cli" || strings.TrimSpace(o.Profile) != o.Profile || strings.TrimSpace(o.Label) != o.Label ||
				e.secretMask(o.Label+"\n"+o.Profile) != "" {
				return store.ErrWorkspaceAccess
			}
			choices = append(choices, store.WorkspaceModel{Profile: o.Profile, Label: o.Label, Deployment: deploymentID(space, list[i])})
		}
	}
	return e.store.PublishWorkspaceModels(t, space, account, choices)
}

// WorkspaceModelCatalog вычисляет варианты заново, до проверки выбранного
// профиля. Участник не передаёт серверу ни адрес, ни идентификатор развёртывания.
func (e *Engine) WorkspaceModelCatalog(t *store.APIToken, space string, form *store.WorkspaceForm, preview bool) ([]WorkspaceModelView, store.WorkspaceSetting, error) {
	m, err := e.store.WorkspaceSelf(t)
	if err != nil || m.Workspace != space {
		return nil, store.WorkspaceSetting{}, store.ErrWorkspaceAccess
	}
	list, idx, err := e.modelsShared()
	if err != nil {
		return nil, store.WorkspaceSetting{}, err
	}
	available := make(map[string]bool, len(idx))
	for _, i := range idx {
		c := list[i]
		if c.Type != "cli" {
			available[deploymentID(space, c)] = c.Trusted
		}
	}
	choices, order, err := e.store.WorkspaceModels(t, space, available, form, preview)
	if err != nil {
		return nil, order, err
	}
	out := make([]WorkspaceModelView, 0, len(choices))
	for _, choice := range choices {
		out = append(out, WorkspaceModelView{Profile: choice.Profile, Label: choice.Label, Trusted: available[choice.Deployment]})
	}
	return out, order, nil
}
