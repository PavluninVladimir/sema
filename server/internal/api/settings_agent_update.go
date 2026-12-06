package api

import (
	"context"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Раздел «Обновление» на «Обзоре» агента (изменение agent-self-update).
// Выпуски проверяет сам агент, Сёма показывает, что он нашёл, и решает
// момент: «Обновить» — по кнопке, «Обновлять: сам» — без неё. Чего агент
// поставить не может (старый агент, у службы нет -update-via), сказано
// плашкой вместо кнопки, а не серой кнопкой без объяснений.

var agentUpdateModes = []string{"по кнопке", "сам"}

func updateModeTitle(mode string) string {
	if mode == engine.AgentUpdateAuto {
		return "сам"
	}
	return "по кнопке"
}

func (s *Server) agentUpdateSection(add func(Component), a *store.Agent, live bool) {
	if a.State != store.AgentOK {
		return
	}
	in, known := s.eng.AgentUpdate(a.Name)
	version := a.Version
	if version == "" {
		version = in.Version
	}
	var rows []Component

	switch {
	case known && in.Unsupported:
		rows = append(rows, mailCallout("agent-update-old", "Агент обновляться не умеет",
			"Он старше 1.0.0: первый выпуск ставится руками один раз — бинарник из выпусков sema-agent на GitHub и "+
				"файлы служб из deploy (раздел «Обновление» в deploy/README.md). Дальше — кнопкой здесь или сам"))
	case known && in.Via == "":
		rows = append(rows, mailCallout("agent-update-noway", "Обновление на машине агента не настроено",
			"Выпуски агент видит, но ставить не берётся: его службе нужен флаг -update-via, а системной — ещё "+
				"установщик (*-update.path). Порядок — deploy/README.md, раздел «Обновление»"))
	}

	ver := Component{Type: "row", Layout: "wide", ID: "agent-version", Subtitle: "Версия"}
	check := Action{Action: "agent_update_check", Target: a.Name, Label: "Проверить сейчас"}
	state, why := engine.AgentUpdateState(a, in)
	offer := in.Offer()
	switch {
	case version == "" && !known:
		ver.Caption = "не названа — агент старше 1.0.0 или ещё не знакомился"
	case !known || in.Latest == "":
		ver.Caption = firstText(version, "не названа") + " · выпусков агент ещё не видел — он проверяет через минуту после старта и раз в шесть часов"
	case offer != "":
		ver.Caption = firstText(version, "не названа") + " · вышла " + in.Latest + publishedText(in.Published)
		if in.Dev {
			ver.Caption += " · стоит сборка руками: сама она не обновится, но выпуск можно поставить кнопкой"
		}
	default:
		ver.Caption = version + " · последняя"
	}
	if in.Page != "" && offer != "" {
		ver.Menu = append(ver.Menu, Action{Action: "$open", Target: in.Page, Label: "Что нового"})
	}
	switch {
	case !live:
		ver.Caption += " · агент не на связи: спросим, когда вернётся"
	case offer != "" && in.Via != "" && !in.Unsupported && state != engine.AgentUpdInstalling:
		label := "Обновить до " + offer
		if state == engine.AgentUpdFailed || state == engine.AgentUpdStuck {
			label = "Попробовать ещё раз"
		}
		ver.Actions = []Action{{Action: "agent_update", Target: a.Name, Label: label, Style: "primary"}}
		ver.Menu = append([]Action{check}, ver.Menu...)
	case !in.Unsupported:
		ver.Actions = []Action{check}
	}
	rows = append(rows, ver)

	switch state {
	case engine.AgentUpdInstalling:
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: "agent-update-state", Level: LevelInfo, Dot: levelDot(LevelInfo),
			Subtitle: "Ставится " + a.UpdateAsked,
			Caption:  "попросили " + whenText(a.UpdateAskedAt) + " · агент вернётся с новой версией сам; не поднимется — вернёт прежнюю"})
	case engine.AgentUpdFailed:
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: "agent-update-state", Level: LevelAlert, Dot: levelDot(LevelAlert),
			Subtitle: "Не встала " + a.UpdateAsked, Caption: why})
	case engine.AgentUpdStuck:
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: "agent-update-state", Level: LevelWarn, Dot: levelDot(LevelWarn),
			Subtitle: "Не поставил " + a.UpdateAsked, Caption: why})
	}
	if known && in.Checked != nil {
		c := "проверял " + whenText(in.Checked.Format(time.RFC3339))
		if in.Error != "" {
			c += " · не вышло: " + in.Error
		}
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: "agent-update-checked", Subtitle: "Выпуски на GitHub", Caption: c})
	}
	if known && in.Result != nil && state == engine.AgentUpdIdle {
		r := in.Result
		c := firstText(r.From, "?") + " → " + r.Version + " · " + whenText(r.At.Format(time.RFC3339))
		if !r.OK {
			c += " · не вышло: " + r.Why
		}
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: "agent-update-last", Subtitle: "Прошлая установка", Caption: c})
	}

	rows = append(rows, Component{Type: "form", ID: "agent-update-mode", Style: formRows,
		Fields: []Field{{Type: "segments", Name: "mode", Label: "Обновлять", Value: updateModeTitle(engine.AgentUpdateMode(a)),
			Options: agentUpdateModes,
			Hint: "«сам» — агент ставит новый выпуск, как только его найдёт; не поднялся — возвращает прежний и ждёт следующего. " +
				"«по кнопке» — новый выпуск приходит карточкой в «Уведомления»"}},
		Submit: &Action{Action: "set_agent_update_mode", Target: a.Name, Label: "Сохранить"}})
	add(Component{Type: "section", ID: "agent-update", Title: "Обновление", Children: rows})
}

// agentUpdatePill — капсула строки списка: «есть 1.0.5».
func (s *Server) agentUpdatePill(a *store.Agent) (Badge, bool) {
	if a.State != store.AgentOK {
		return Badge{}, false
	}
	in, ok := s.eng.AgentUpdate(a.Name)
	if !ok {
		return Badge{}, false
	}
	switch state, _ := engine.AgentUpdateState(a, in); state {
	case engine.AgentUpdFailed:
		return Badge{Text: "не обновился", Level: LevelAlert}, true
	case engine.AgentUpdInstalling:
		return Badge{Text: "ставится " + a.UpdateAsked, Level: LevelInfo}, true
	}
	if v := in.Offer(); v != "" {
		return Badge{Text: "есть " + v, Level: LevelInfo}, true
	}
	return Badge{}, false
}

func publishedText(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return " (" + whenText(t.Format(time.RFC3339)) + ")"
}

// agentUpdateActions — действия раздела.
func (s *Server) agentUpdateActions(req actionRequest) (string, error) {
	switch req.Action {
	case "agent_update":
		return stayOnAgents(req, agentsScreen), s.eng.InstallAgentUpdate(context.Background(), req.Target, "человек")
	case "agent_update_check":
		_, err := s.eng.CheckAgentUpdate(context.Background(), req.Target)
		return stayOnAgents(req, agentsScreen), err
	case "set_agent_update_mode":
		return stayOnAgents(req, agentsScreen), s.eng.SetAgentUpdateMode(req.Target, req.Params["mode"], "человек")
	}
	return "", errUnhandled
}
