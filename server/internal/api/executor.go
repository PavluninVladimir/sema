package api

import (
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func executorRow(a *store.Assignment, label string, managed, graph bool) Component {
	state := map[string]string{
		store.ExecReady: "ждёт исполнителя", store.ExecBusy: "шаг у исполнителя", store.ExecPaused: "остановлено", store.ExecWaiting: "ждёт вашего решения", store.ExecDone: "выполнено", store.ExecCancelled: "отменено",
	}[a.State]
	id := strconv.FormatInt(a.ID, 10)
	done, total := a.Progress()
	lines := []string{fmt.Sprintf("%s · выполнено %d из %d", label, done, total)}
	if managed {
		lines = append(lines, pluralRu(a.Turns, "ход", "хода", "ходов"))
	}
	if managed && !graph {
		for _, step := range a.Steps {
			if step.State == store.StepDone && step.Result != "" {
				lines = append(lines, step.Result)
			}
		}
	}
	if cur := a.Current(); cur != nil && a.State != store.ExecCancelled {
		lines = append(lines, cur.Text)
	}
	if a.Question != "" {
		lines = append(lines, a.Question)
	}
	c := Component{Type: "row", ID: "assign-" + id, Icon: "list.bullet", Subtitle: a.Goal, Caption: strings.Join(lines, " · "), Badges: []Badge{{Text: state}}}
	if managed {
		c.Layout = "wide"
	}
	if a.State == store.ExecDone || a.State == store.ExecCancelled {
		return c
	}
	if a.State == store.ExecWaiting || a.State == store.ExecPaused {
		if !managed && (a.State != store.ExecWaiting || a.Question == "") {
			c.Actions = append(c.Actions, Action{Action: "assign_resume", Target: id, Label: "Продолжить", Style: "primary"})
		}
	} else {
		if managed {
			c.Actions = append(c.Actions, Action{Action: "assign_status", Target: id, Label: "Обновить статус"})
		}
		c.Actions = append(c.Actions, Action{Action: "assign_pause", Target: id, Label: "Остановить"})
	}
	warning := "Уже запущенные внешние программы нужно остановить отдельно."
	if managed {
		warning = "Станция прервёт текущий ход при следующей проверке связи. Уже выполненные действия сохранятся."
	}
	c.Actions = append(c.Actions, Action{Action: "assign_cancel", Target: id, Label: "Отменить…", Style: "destructive", Confirm: "Отменить поручение «" + a.Goal + "»? Сёма перестанет принимать результаты. " + warning, ConfirmOK: "Отменить поручение"})
	return c
}

func managedForm(profiles []engine.ManagedProfile) Component {
	field := Field{Type: "picker", Name: "profile", Label: "Исполнитель и рабочая папка", ShowSelection: true}
	for _, p := range profiles {
		field.Options = append(field.Options, p.Key)
		field.OptionLabels = append(field.OptionLabels, fmt.Sprintf("%s · %s · %s · %s · %s", p.Client, p.Label, p.Station, p.Model, pluralRu(p.Limit, "ход", "хода", "ходов")))
	}
	field.Value = profiles[0].Key
	return Component{Type: "form", ID: "managed-task", Title: "Новое поручение на станции", Fields: []Field{
		field, {Type: "text", Name: "goal", Label: "Цель"}, {Type: "textarea", Name: "checks", Label: "Что проверить", Hint: "Каждый шаг с новой строки. Роль можно указать перед чертой, например «Ревью | Проверить поиск». Доступны дизайн, разработка, проверка, ревью и исправление. Не вводите секреты."},
		{Type: "text", Name: "build", Label: "Сборка (необязательно)", Hint: "Например, номер версии или идентификатор коммита."},
		{Type: "text", Name: "budget", Label: "Лимит ходов (необязательно)", Hint: "По умолчанию действует лимит профиля. Повторные попытки тоже расходуют ходы."},
		{Type: "toggle", Name: "consent", Label: "Разрешаю передачу выбранному исполнителю", Hint: "Модель может использовать внешнюю сеть и расходовать средства."},
	}, Submit: &Action{Action: "assign_managed", Target: rand.Text(), Label: "Передать исполнителю", Style: "primary"}}
}

func managedResume(a *store.Assignment, revision int64) Component {
	id := fmt.Sprint(a.ID)
	c := Component{Type: "form", ID: "managed-resume-" + id, Title: "Продолжить поручение №" + id,
		Submit: &Action{Action: "assign_managed_resume", Target: fmt.Sprintf("%d~%d", a.ID, revision), Label: "Продолжить в том же сеансе", Style: "primary"}}
	label := "Уточнение для исполнителя (необязательно)"
	if a.State == store.ExecWaiting && a.Question != "" {
		label = "Ваш ответ исполнителю"
	}
	c.Fields = []Field{{Type: "text", Name: "answer", Label: label, Hint: "Ответ не меняет права исполнителя. Не передавайте секреты."}}
	return c
}

// Keep only the submitted user's non-secret fields in this response. Never
// change the recipient or renew a stale answer on a newer revision.
func restoreManagedForm(cs []Component, req actionRequest) {
	for i := range cs {
		c := &cs[i]
		if c.Submit != nil && c.Submit.Action == req.Action {
			if req.Action == "assign_managed" {
				same := false
				for _, field := range c.Fields {
					if field.Name == "profile" {
						for _, key := range field.Options {
							if key == req.Params["profile"] {
								same = true
							}
						}
					}
				}
				if !same {
					continue
				}
				c.Submit.Target = req.Target
			} else if c.Submit.Target != req.Target {
				continue
			}
			for k := range c.Fields {
				f := &c.Fields[k]
				switch f.Name {
				case "goal", "checks", "profile", "answer", "budget", "build":
					f.Value = req.Params[f.Name]
				}
			}
		}
		restoreManagedForm(c.Children, req)
	}
}

func enrichExecutorRow(row *Component, a *store.Assignment, p store.ExecutorPlan, revision int64) {
	if p.Build != "" {
		row.Caption += " · сборка " + p.Build
	}
	if p.Budget > 0 {
		row.Caption += fmt.Sprintf(" · осталось ходов %d из %d", max(0, p.Budget-a.Turns), p.Budget)
	}
	if p.Budget > 0 && a.Turns >= p.Budget {
		var actions []Action
		for _, act := range row.Actions {
			if act.Action != "assign_resume" {
				actions = append(actions, act)
			}
		}
		row.Actions = actions
		return
	}
	if a.State == store.ExecCancelled {
		return
	}
	for _, node := range p.Nodes {
		if node.BuildDependent() {
			row.Actions = append(row.Actions, Action{Action: "assign_build", Target: fmt.Sprintf("%d~%d", a.ID, revision), Label: "Сменить сборку…", Prompt: "Введите новую сборку. Сёма остановит текущий ход и сбросит зависимые проверки.", Value: p.Build})
			break
		}
	}
}

func executorGraph(a *store.Assignment, p store.ExecutorPlan) Component {
	c := Component{Type: "rowgroup", ID: fmt.Sprintf("executor-plan-%d", a.ID), Subtitle: fmt.Sprintf("План поручения №%d", a.ID)}
	for i, n := range p.Nodes {
		step := a.Steps[i]
		var details []string
		if n.Model != "" {
			details = append(details, n.Model)
		}
		if len(n.After) > 0 {
			label := "После"
			deps := n.After
			if wait := p.Blockers(a.Steps, i); len(wait) > 0 {
				label = "Ожидает"
				deps = wait
			}
			var refs []string
			for _, d := range deps {
				refs = append(refs, fmt.Sprintf("№%d", d))
			}
			details = append(details, label+" "+strings.Join(refs, ", "))
		}
		for _, v := range []string{n.Requirement, n.Decision, n.Component, strings.Join(n.Screens, ", "), n.Scenario, n.Test, step.Result} {
			if v != "" {
				details = append(details, v)
			}
		}
		if n.UI() {
			details = append(details, "UI/UX v5.0")
		}
		item := Component{Type: "row", Layout: "wide", ID: fmt.Sprintf("executor-%d-step-%d", a.ID, i+1), Subtitle: fmt.Sprintf("%d. %s · %s", i+1, n.RoleLabel(), step.Text), Caption: strings.Join(details, " · ")}
		if step.State == store.StepDone {
			item.Badges = []Badge{{Text: "Проверено", Level: LevelOK}}
		}
		c.Children = append(c.Children, item)
	}
	return c
}
