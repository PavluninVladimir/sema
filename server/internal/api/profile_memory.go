package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const localCodeMemoryScreen = "memory:local"

func profileMemoryDocument(doc *Document, view store.ProfileCodeMemory, err error, local bool) {
	doc.Heading = "Память кода"
	doc.Subheading = "На сервере · только чтение"
	if local {
		doc.Subheading = "На этом Mac · только чтение"
	} else if view.Replica {
		doc.Subheading = "На сервере · копия с этого Mac · до 50 подтверждённых записей"
	}
	doc.ActiveFilter = view.Area
	for _, area := range view.Areas {
		doc.Filters = append(doc.Filters, Filter{ID: area, Title: area})
	}
	denied := errors.Is(err, engine.ErrProfileDenied)
	scopeDenied := errors.Is(err, store.ErrFederation)
	switch {
	case !local && denied:
		doc.Components = []Component{emptyState("Нет доступа к профилю сервера",
			"Проверьте разрешение на работу с профилем в настройках сервера.", "brain")}
	case !local && scopeDenied:
		doc.Components = []Component{emptyState("Нет доступа к области",
			"На сервере откройте «Устройства и синхронизация» → «Доступ к профилю сервера» и разрешите показывать нужную область на этом Mac.", "brain")}
	case err != nil:
		doc.Components = []Component{emptyState("Не удалось прочитать память кода", "Попробуйте обновить экран.", "brain")}
	case view.NoAreas:
		title := "На сервере нет областей памяти кода"
		if local {
			title = "На этом Mac нет областей памяти кода"
		}
		doc.Components = []Component{emptyState(title, "", "brain")}
	default:
		group := Component{Type: "section", Title: "Подтверждённые записи"}
		for _, item := range view.Items {
			group.Children = append(group.Children, Component{Type: "text", Text: item})
		}
		if len(group.Children) == 0 {
			group.Children = []Component{emptyState("Нет доступных записей", "Здесь появятся подтверждённые факты и уроки.", "brain")}
		}
		doc.Components = []Component{group}
	}
	if !local && (view.NoAreas || denied || scopeDenied) {
		doc.ToolbarActions = []Action{{Action: "$goto", Target: localCodeMemoryScreen, Label: "Открыть память на этом Mac"}}
	}
	if local {
		doc.ToolbarActions = []Action{{Action: "$goto", Target: "memory", Label: "Вернуться к памяти профиля"}}
	}
}

func (s *Server) profileMemoryOptions(r *http.Request, peer, search string) (screenOpt, string) {
	view, err := s.eng.Federation().ReadProfileCodeMemory(r.Context(), peer, r.URL.Query().Get("filter"), search)
	return profileMemoryView(view, err, false), view.Revision
}

func (s *Server) localCodeMemoryOptions(r *http.Request, search string) screenOpt {
	view, err := s.eng.Store().LocalCodeMemory(r.Context(), r.URL.Query().Get("filter"), strings.ToLower(search))
	return profileMemoryView(view, err, true)
}

func profileMemoryView(view store.ProfileCodeMemory, err error, local bool) screenOpt {
	return func(o *screenOptions) {
		o.profileMemory = func(doc *Document) { profileMemoryDocument(doc, view, err, local) }
	}
}
