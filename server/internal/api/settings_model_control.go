package api

import (
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	modelsTabControl         = "control"
	modelControlScreen       = modelsScreen + "~" + modelsTabControl
	modelControlActionPrefix = "model_control_"
)

func isModelControlScreen(screen string) bool {
	addr, _ := splitHighlight(screen)
	section, entity, tab := splitEntity(addr)
	return section == modelsScreen && strings.TrimSpace(entity) == "" && tab == modelsTabControl
}

func isModelControlRolesScreen(screen string) bool {
	addr, _ := splitHighlight(screen)
	section, entity, tab := splitEntity(addr)
	return section == modelsScreen && strings.TrimSpace(entity) == "" && tab == modelsTabRoles
}

func modelControlOwner(kind string) bool {
	return kind == "desk" || kind == "session" || kind == "local"
}

func (s *Server) modelControlAction(req actionRequest, op string) (string, error) {
	peer := strings.TrimSpace(req.Target)
	if !req.owner || req.ctx == nil || peer == "" || !isModelControlScreen(req.Screen) {
		return "", store.ErrFederation
	}
	switch op {
	case "grant", "grant_keys":
		if req.desk || auth.DeskOn() {
			return "", store.ErrFederation
		}
	case "preview", "claim", "claim_keys":
		if !req.desk {
			return "", store.ErrFederation
		}
	case "cancel", "sync", "return", "release_conflict", "retry":
	default:
		return "", store.ErrFederation
	}
	return modelControlScreen, s.eng.ChangeModelControl(req.ctx, op, peer)
}

func modelControlStatus(info engine.ModelControlInfo, desk bool) Component {
	peer := info.Peer
	for _, p := range info.Peers {
		if p.ID == info.Peer {
			peer = p.Name
			break
		}
	}
	title, level := "Состояние управления неизвестно", LevelWarn
	switch info.Mode {
	case "", "local":
		title, level = "Модели вызывает сервер Сёмы", LevelInfo
		if desk {
			title = "Модели вызывает этот компьютер"
		}
		peer = ""
	case "grant":
		title, level = "Ожидается подтверждение на компьютере", LevelInfo
	case "preview":
		title, level = "Перенос ожидает вашего подтверждения", LevelInfo
	case "pending":
		title, level = "Перенос ещё не завершён", LevelWarn
	case "remote":
		title, level = "Модели вызывает сервер Сёмы", LevelInfo
	case "host":
		title, level = "Сервер Сёмы вызывает модели для компьютера", LevelInfo
	case "returning":
		title, level = "Возврат управления ещё не завершён", LevelWarn
	case "blocked":
		title, level = "Управление моделями недоступно", LevelAlert
	}
	return Component{Type: "row", Subtitle: title, Level: level, Meta: peer, Caption: info.Notice}
}

func modelControlOverview(info engine.ModelControlInfo, desk bool) Component {
	row := modelControlStatus(info, desk)
	row.Actions = []Action{{Action: "$goto", Target: modelControlScreen, Label: "Управление моделями", Style: "primary"}}
	return row
}

func modelControlSection(info engine.ModelControlInfo, deskClient, deskMode bool) Component {
	status := modelControlStatus(info, deskMode)
	action := func(op, peer, label string) Action {
		return Action{Action: modelControlActionPrefix + op, Target: peer, Label: label}
	}
	confirm := func(op, peer, label, description string) Action {
		out := action(op, peer, label)
		out.Confirm, out.ConfirmOK = description, label
		return out
	}
	primary := func(a Action) Action {
		a.Style = "primary"
		return a
	}
	var rows []Component
	switch info.Mode {
	case "", "local":
		for _, peer := range info.Peers {
			row := Component{Type: "row", Subtitle: peer.Name, Meta: peer.ID, Caption: "Агент не на связи"}
			if peer.Online {
				row.Caption = "Агент на связи"
				if deskClient {
					row.Actions = []Action{confirm("preview", peer.ID, "Проверить перенос", "Отправить серверу настройки моделей для проверки без ключей провайдеров? Управление останется здесь до вашего подтверждения.")}
				} else if !deskMode {
					row.Actions = []Action{
						primary(confirm("grant", peer.ID, "Разрешить приём", "Разрешить этому компьютеру передать управление моделями серверу Сёмы в ближайшие 10 минут?")),
						confirm("grant_keys", peer.ID, "Разрешить приём с ключами", "Разрешить этому компьютеру передать серверу Сёмы управление моделями и, после подтверждения владельца, ключи провайдеров? Разрешение действует 10 минут."),
					}
				}
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			label := "Нет подключённых компьютеров"
			if deskMode {
				label = "Не подключён сервер Сёмы"
			}
			rows = append(rows, Component{Type: "row", Subtitle: label, Actions: []Action{
				{Action: "$goto", Target: fedAddr("1"), Label: "Открыть «Другие Сёмы»"},
			}})
		}
	case "grant":
		if info.Keys {
			status.Badges = []Badge{{Text: "Приём ключей разрешён"}}
		}
		status.Actions = []Action{action("cancel", info.Peer, "Отозвать разрешение")}
	case "preview":
		if deskClient {
			status.Actions = []Action{
				primary(confirm("claim", info.Peer, "Передать управление серверу", "Передать серверу управление моделями без ключей провайдеров? Запросы к моделям будут выполняться через сервер.")),
			}
			if info.Keys {
				status.Actions = append(status.Actions, confirm("claim_keys", info.Peer, "Передать серверу управление и ключи", "Передать серверу управление моделями и ключи провайдеров? Сервер сможет использовать эти ключи для запросов к провайдерам."))
			}
			status.Actions = append(status.Actions, action("cancel", info.Peer, "Отменить"))
			for _, name := range info.Preview {
				rows = append(rows, Component{Type: "row", Subtitle: name})
			}
		}
	case "pending", "returning":
		status.Actions = []Action{action("retry", info.Peer, "Проверить и продолжить")}
	case "remote":
		returnAction := confirm("return", info.Peer, "Вернуть управление компьютеру", "Синхронизировать настройки и вернуть управление моделями этому компьютеру?")
		if info.Conflict {
			returnAction = confirm("release_conflict", info.Peer, "Вернуть без синхронизации", "Вернуть управление компьютеру без синхронизации? Изменения каждого устройства сохранятся на нём.")
		}
		status.Actions = []Action{action("sync", info.Peer, "Синхронизировать"), primary(returnAction)}
	}
	return Component{Type: "section", ID: "model-control", Title: "Управление моделями", Children: append([]Component{status}, rows...)}
}
