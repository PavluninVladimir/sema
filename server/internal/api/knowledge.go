package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const hub = personalScreen + "~hub:"

var wikiTemplates = map[string]string{
	"Протокол встречи":      "## Участники\n\n## Решения\n\n## Поручения\n- [ ] ",
	"Архитектурное решение": "## Контекст\n\n## Варианты\n\n## Решение\n\n## Последствия\n",
	"Инструкция":            "## Цель\n\n## Подготовка\n\n## Шаги\n1. \n\n## Проверка\n",
}
var workStatuses = []string{"К выполнению", "В работе", "Готово"}
var workKeys = []string{"todo", "working", "done"}

func taskAddr(id string) string { return personalScreen + "~edit:" + id }
func wikiAddr(id string) string { return wikiScreen + ":view:" + id }
func pageLabel(p store.WikiPage) string {
	prefix := ""
	if p.Favorite {
		prefix = "★ "
	}
	if p.Parent != "" {
		prefix += "↳ "
	}
	return prefix + p.Title
}
func hubTabs(project string) []Filter {
	tabs := []Filter{{ID: hub + "list", Title: "Список"}, {ID: hub + "board", Title: "Доска"}, {ID: hub + "calendar", Title: "Календарь"}, {ID: hub + "access", Title: "Доступ"}}
	if project != "" {
		tabs = append(tabs, Filter{ID: hub + "summary", Title: "Проект"})
	}
	return tabs
}
func projectTabs(doc *Document, project string) []Filter {
	tabs := hubTabs(project)
	if doc.deskLive && project != "" {
		tabs[len(tabs)-1].Title = "Настройки проекта"
	}
	return tabs
}
func pick(name, label, value string, options ...string) Field {
	return Field{Type: "picker", Name: name, Label: label, Value: value, Options: options}
}
func workField(name, label, value string) Field {
	return Field{Type: "text", Name: name, Label: label, Value: value}
}
func workForm(id, title, action, target, label string, fields ...Field) Component {
	return Component{Type: "form", ID: id, Title: title, Fields: fields, Submit: &Action{Action: action, Target: target, Label: label, Style: "primary"}}
}
func workGo(addr, label string) Action {
	return Action{Action: "$goto", Target: addr, Label: label, Style: "plain"}
}
func workButton(label, action, target string) Action {
	return Action{Label: label, Action: "knowledge_" + action, Target: target}
}
func workButtons(doc *Document, actions ...Action) {
	doc.Components = append(doc.Components, Component{Type: "button", Actions: actions})
}
func workRow(doc *Document, title, caption string, actions ...Action) {
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: title, Caption: caption, Actions: actions})
}
func workStatus(t store.PersonalTask) int {
	if t.Done {
		return 2
	}
	if t.Started {
		return 1
	}
	return 0
}
func workCaption(t store.PersonalTask) string {
	status := workStatuses[workStatus(t)]
	if t.Cancelled {
		status = "Отменено"
	}
	return strings.Trim(strings.Join([]string{fmt.Sprintf("№ %d", t.Number), status, t.Assignee, t.Due}, " · "), " · ")
}
func projectForm(doc *Document, projects []store.PersonalProject, id string) error {
	p := store.PersonalProject{ID: rand.Text(), Owner: "Я", Phase: "Планирование"}
	doc.Heading = "Новый проект"
	if id != "" {
		for _, pr := range projects {
			if pr.ID == id {
				p = pr
			}
		}
		doc.Heading = "Изменить проект"
	}
	doc.Components = []Component{backCrumb(wikiScreen+wikiScope(id), "Вики", doc.Heading), workForm("new-project", "", "personal_project", fmt.Sprintf("%s~%d", p.ID, p.Version), "Сохранить проект",
		workField("name", "Название проекта", p.Name), workField("code", "Код", p.Code), projectColorField(p.MeetingColor), workField("goal", "Цель", p.Goal), Field{Type: "textarea", Name: "details", Label: "Описание", Value: p.Details}, workField("owner", "Владелец", p.Owner), workField("lead", "Ответственный", p.Lead), workField("members", "Участники", p.Members), Field{Type: "date", Name: "deadline", Label: "Срок", Value: p.Deadline}, pick("phase", "Статус", p.Phase, "Планирование", "В работе", "Пауза", "Завершён"))}
	if doc.deskLive {
		value := p.CustomFields
		if value == "" {
			value = "[]"
		}
		form := &doc.Components[1]
		form.Fields = append(form.Fields, Field{Type: "project_fields", Name: "custom_fields", Label: "Дополнительные поля", Value: value})
	}
	return nil
}
func parseChecks(v string) []store.CheckItem {
	var out []store.CheckItem
	for _, line := range strings.Split(v, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		done := strings.HasPrefix(line, "[x]") || strings.HasPrefix(line, "[X]")
		if done || strings.HasPrefix(line, "[ ]") {
			line = strings.TrimSpace(line[3:])
		}
		if line != "" {
			out = append(out, store.CheckItem{Text: line, Done: done})
		}
	}
	return out
}
func (s *Server) taskExtras(doc *Document, t store.PersonalTask) error {
	st := s.eng.Store()
	var lines []string
	done := 0
	for _, c := range t.Checks {
		prefix := "[ ] "
		if c.Done {
			prefix = "[x] "
			done++
		}
		lines = append(lines, prefix+c.Text)
	}
	priority := pick("priority", "Приоритет", strconv.Itoa(t.Priority), "1", "2", "3")
	priority.OptionLabels = []string{"Низкий", "Средний", "Высокий"}
	reminder := pick("reminder", "Напомнить в 09:00", t.Reminder, "", "В день срока", "За день", "За неделю")
	reminder.OptionLabels = append([]string{"Без напоминания"}, reminder.Options[1:]...)
	form := &doc.Components[1]
	form.Fields = append(form.Fields, Field{Type: "textarea", Name: "details", Label: "Описание", Value: t.Details}, workField("assignee", "Исполнитель", t.Assignee), priority, Field{Type: "textarea", Name: "checks", Label: "Чек-лист", Hint: "Каждый пункт с новой строки. [x] означает выполнено.", Value: strings.Join(lines, "\n")}, workField("comment", "Добавить комментарий", ""), reminder)
	if t.Version == 0 {
		return nil
	}
	target := personalTarget(t)
	doc.Heading = fmt.Sprintf("№ %d · %s", t.Number, t.Title)
	doc.Subheading = workCaption(t) + " · Автор — Я"
	if doc.deskLive || doc.pwaLive {
		meetings, err := st.TaskMeetings(t.ID)
		if err != nil {
			return err
		}
		for _, meeting := range meetings {
			if meeting.Cancelled {
				workRow(doc, meeting.Title, "Встреча отменена")
			} else {
				workRow(doc, meeting.Title, "Встреча", calendarLink("calendar:event~"+meeting.Event, "Открыть"))
			}
		}
	}
	actions := []Action{workButton("В работу", "working", target), workButton("Срок сегодня", "today", target), workButton("Дублировать", "copy", target+"~"+rand.Text()), workGo(hub+"history:"+t.ID, "История"), workGo(hub+"share:task:"+t.ID, "Открыть доступ")}
	if t.Due != "" {
		actions = append(actions, workGo(hub+"share:date:"+t.ID, "Опубликовать срок"))
	}
	workButtons(doc, actions...)
	if t.Comments != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: t.Comments})
	}
	doc.Components = append(doc.Components, Component{Type: "header", Text: fmt.Sprintf("Чек-лист · %d из %d", done, len(t.Checks))})
	for i, c := range t.Checks {
		key := target + "~" + strconv.Itoa(i)
		label := "Отметить"
		if c.Done {
			label = "Снять отметку"
		}
		buttons := []Action{workButton(label, "toggle", key)}
		if t.Parent == "" {
			buttons = append(buttons, workGo(hub+"convert:"+key, "В подзадачу"))
		}
		workRow(doc, c.Text, "", buttons...)
	}
	if t.Parent != "" {
		workButtons(doc, workGo(taskAddr(t.Parent), "К родителю"))
	} else {
		var children []store.PersonalTask
		closed := 0
		for _, d := range []bool{false, true} {
			all, e := st.PersonalTasks(d)
			if e != nil {
				return e
			}
			for _, child := range all {
				if child.Parent == t.ID {
					children = append(children, child)
					if d {
						closed++
					}
				}
			}
		}
		doc.Components = append(doc.Components, Component{Type: "header", Text: fmt.Sprintf("Подзадачи · %d из %d", closed, len(children))})
		for _, c := range children {
			workRow(doc, c.Title, workCaption(c), workGo(taskAddr(c.ID), "Открыть"))
		}
		workButtons(doc, workGo(personalScreen+"~new:parent:"+t.ID+wikiScope(t.Project), "Добавить подзадачу"))
	}
	links, e := st.WorkLinks()
	if e != nil {
		return e
	}
	pages, e := st.WikiPages("", "")
	if e != nil {
		return e
	}
	field := pick("page", "Страница", "", "")
	field.OptionLabels = []string{"Выберите страницу"}
	linked := map[string]bool{}
	for _, l := range links {
		if l.Task == t.ID {
			linked[l.Page] = true
		}
	}
	for _, p := range pages {
		if p.Project != t.Project && !linked[p.ID] {
			continue
		}
		if linked[p.ID] {
			workRow(doc, p.Title, "Вики", workGo(wikiAddr(p.ID), "Открыть"), workButton("Отвязать", "unlink", t.ID+"~"+p.ID))
		} else {
			field.Options = append(field.Options, p.ID)
			field.OptionLabels = append(field.OptionLabels, p.Title)
		}
	}
	if len(field.Options) > 1 {
		doc.Components = append(doc.Components, workForm("link-page", "", "knowledge_linkpage", t.ID, "Привязать", field))
	}
	workButtons(doc, workGo(wikiScreen+":new:task:"+t.ID+wikiScope(t.Project), "Создать страницу"), workGo(hub+"compare:"+target, "Сверить чек-лист"))
	return nil
}
func (s *Server) pageExtras(doc *Document, p store.WikiPage) error {
	st := s.eng.Store()
	scope := wikiScope(p.Project)
	workButtons(doc, workGo(personalScreen+"~new:page:"+p.ID+scope, "Создать задачу"), workGo(hub+"drafts:"+p.ID, "Извлечь поручения"), workGo(wikiScreen+":new:child:"+p.ID+scope, "Вложенная страница"), workGo(hub+"versions:"+p.ID, "Версии"), workGo(hub+"share:page:"+p.ID, "Открыть доступ"), workGo(hub+"share:fragment:"+p.ID, "Фрагмент"))
	links, e := st.WorkLinks()
	if e != nil {
		return e
	}
	linked := map[string]bool{}
	for _, l := range links {
		if l.Page == p.ID {
			linked[l.Task] = true
		}
	}
	f := pick("task", "Задача", "", "")
	f.OptionLabels = []string{"Выберите задачу"}
	for _, done := range []bool{false, true} {
		tasks, e := st.PersonalTasks(done)
		if e != nil {
			return e
		}
		for _, t := range tasks {
			if t.Project != p.Project && !linked[t.ID] {
				continue
			}
			if linked[t.ID] {
				workRow(doc, t.Title, workCaption(t), workGo(taskAddr(t.ID), "Открыть"), workButton("Отвязать", "unlink", t.ID+"~"+p.ID))
				doc.Components[len(doc.Components)-1].ID = diagramTaskRowID(p.ID, t.ID, t.Details)
			} else {
				f.Options = append(f.Options, t.ID)
				f.OptionLabels = append(f.OptionLabels, workCaption(t)+" · "+t.Title)
			}
		}
	}
	if len(f.Options) > 1 {
		doc.Components = append(doc.Components, workForm("link-task", "", "knowledge_linktask", p.ID, "Привязать", f))
	}
	pages, e := st.WikiPages(p.Project, "")
	if e != nil {
		return e
	}
	edges, e := st.WikiNeighbors(p.ID)
	if e != nil {
		return e
	}
	f = pick("other", "Ссылка", "", "")
	f.OptionLabels = []string{"Выберите страницу"}
	for _, other := range pages {
		if other.ID == p.ID || other.Project != p.Project {
			continue
		}
		gotoPage := workGo(wikiAddr(other.ID), "Открыть")
		if other.Parent == p.ID {
			workRow(doc, other.Title, "Вложенная страница", gotoPage)
		}
		if p.Parent == other.ID {
			workRow(doc, other.Title, "Родитель", gotoPage)
		}
		exists := false
		for _, edge := range edges {
			if edge.Task == other.ID {
				workRow(doc, other.Title, "Обратная ссылка", gotoPage)
			}
			if edge.Page == other.ID {
				exists = true
				workRow(doc, other.Title, "Ссылка", gotoPage, workButton("Убрать", "unedge", p.ID+"~"+other.ID))
			}
		}
		if !exists {
			f.Options = append(f.Options, other.ID)
			f.OptionLabels = append(f.OptionLabels, other.Title)
		}
	}
	if len(f.Options) > 1 {
		doc.Components = append(doc.Components, workForm("edge", "", "knowledge_edge", p.ID, "Добавить ссылку", f))
	}
	return nil
}
func (s *Server) knowledgeAction(r actionRequest) (string, error) {
	op, ok := strings.CutPrefix(r.Action, "knowledge_")
	if !ok {
		return "", errUnhandled
	}
	st := s.eng.Store()
	args := strings.Split(r.Target, "~")
	id := args[0]
	params := r.Params
	switch op {
	case "project_secret_link", "project_secret_unlink", "project_secret_create", "project_secret_update":
		return s.projectSecretAction(r)
	case "project_file", "project_query":
		return s.projectDocumentAction(r)
	case "import":
		return s.importMaterial(r)
	case "filters":
		return filterTarget(r)
	case "linkpage":
		return taskAddr(id), st.LinkWork(id, params["page"], true)
	case "linktask":
		return wikiAddr(id), st.LinkWork(params["task"], id, true)
	case "edge":
		return wikiAddr(id), st.WikiLink(id, params["other"], true)
	case "unlink", "unedge":
		if len(args) != 2 {
			return "", store.ErrWikiConflict
		}
		if op == "unedge" {
			return wikiAddr(id), st.WikiLink(id, args[1], false)
		}
		return r.Screen, st.LinkWork(id, args[1], false)
	case "preview", "confirm", "withdraw":
		return s.shareAction(r, op)
	}
	if len(args) < 2 {
		return "", store.ErrPersonalTaskChanged
	}
	version, e := strconv.ParseInt(args[1], 10, 64)
	if e != nil {
		return "", e
	}
	if op == "restore" && len(args) == 3 {
		old, e := strconv.ParseInt(args[2], 10, 64)
		if e != nil {
			return "", e
		}
		return wikiAddr(id), st.RestoreWiki(id, version, old)
	}
	if op == "extract" {
		var items []store.WorkDraft
		for i := 0; i < 1000; i++ {
			key := strconv.Itoa(i)
			title, ok := params["title"+key]
			if !ok {
				break
			}
			if truthy(params["take"+key]) {
				items = append(items, store.WorkDraft{Title: title, Assignee: params["who"+key], Due: params["due"+key]})
			}
		}
		if len(items) == 0 {
			return "", errors.New("Выберите поручения.")
		}
		return wikiAddr(id), st.ApplyDrafts(id, version, items)
	}
	t, e := st.PersonalTask(id)
	if e != nil || version != t.Version {
		return "", store.ErrPersonalTaskChanged
	}
	switch op {
	case "todo", "working", "done":
		t.Started = op == "working"
		t.Done = op == "done"
	case "today":
		t.Due = s.calendarTime().In(time.Local).Format(time.DateOnly)
	case "copy":
		if len(args) != 3 || len(args[2]) != 26 || strings.Trim(args[2], "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			return "", store.ErrPersonalTaskChanged
		}
		return taskAddr(args[2]), st.DuplicateTask(id, version, args[2])
	case "toggle", "convert":
		if len(args) != 3 {
			return "", store.ErrPersonalTaskChanged
		}
		i, e := strconv.Atoi(args[2])
		if e != nil || i < 0 || i >= len(t.Checks) {
			return "", store.ErrPersonalTaskChanged
		}
		if op == "convert" {
			return taskAddr(id), st.ConvertCheck(id, version, i, params["assignee"], params["due"])
		}
		t.Checks[i].Done = !t.Checks[i].Done
	case "compare":
		missing, e := st.MissingChecks(t)
		if e != nil {
			return "", e
		}
		if strings.Join(missing, "\n") != params["items"] {
			return "", store.ErrWikiConflict
		}
		for _, text := range missing {
			t.Checks = append(t.Checks, store.CheckItem{Text: text})
		}
	default:
		return "", errUnhandled
	}
	return r.Screen, st.SavePersonalTask(t)
}
