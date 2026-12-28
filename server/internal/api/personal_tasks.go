package api

import (
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const personalScreen = "tasks:personal"

func isPersonalScreen(screen string) bool {
	screen, _ = splitHighlight(screen)
	return screen == personalScreen || strings.HasPrefix(screen, personalScreen+"~") || strings.HasPrefix(screen, personalScreen+"@")
}

func taskViews(doc *Document, active string) {
	doc.Active = personalScreen
	doc.Tabs = []Filter{{ID: personalScreen, Title: "Открытые"}, {ID: personalScreen + "~working", Title: "В работе"}, {ID: personalScreen + "~done", Title: "Выполненные"}}
	doc.ActiveTab = active
}

func personalTarget(t store.PersonalTask) string {
	return t.ID + "~" + strconv.FormatInt(t.Version, 10)
}

func (s *Server) personalPage(doc *Document, screen string) error {
	base, project, _ := strings.Cut(screen, "@")
	_, address, _ := strings.Cut(base, "~")
	part, returnView, _ := strings.Cut(address, "~")
	if returnView != "" && ((returnView != "working" && returnView != "done") ||
		(part != "new" && !strings.HasPrefix(part, "edit:"))) {
		return errors.New("Откройте список дел заново.")
	}
	doc.Active, doc.Layout = personalScreen, "read"
	st := s.eng.Store()
	projects, err := st.PersonalProjects()
	if err != nil {
		return err
	}
	names := map[string]string{"": "Без проекта"}
	options, labels := []string{""}, []string{"Без проекта"}
	for _, p := range projects {
		names[p.ID] = p.Name
		options = append(options, p.ID)
		labels = append(labels, p.Name)
	}
	if _, ok := names[project]; !ok {
		return errors.New("Проект не найден. Откройте список проектов заново.")
	}
	suffix := ""
	if project != "" {
		suffix = "@" + project
	}
	if part == "project" {
		doc.Heading = "Новый проект"
		parent, label := personalScreen, "Трекер"
		if doc.deskLive || doc.pwaLive {
			parent, label = wikiScreen, "Вики"
		}
		doc.Components = []Component{backCrumb(parent, label, doc.Heading), {Type: "form", ID: "new-project",
			Fields: []Field{{Type: "text", Name: "name", Label: "Название проекта"}},
			Submit: &Action{Action: "personal_project", Target: rand.Text() + "~0", Label: "Создать проект", Style: "primary"}}}
		return nil
	}
	if part == "new" || strings.HasPrefix(part, "edit:") {
		task := store.PersonalTask{ID: rand.Text(), Project: project}
		doc.Heading = "Новая задача"
		back := personalScreen
		save := "Добавить"
		if part != "new" {
			var err error
			task, err = st.PersonalTask(strings.TrimPrefix(part, "edit:"))
			if err != nil {
				return errors.New("Дело недоступно. Вернитесь к списку.")
			}
			if task.Done {
				back += "~done"
			}
			doc.Heading = "Изменить задачу"
			save = "Сохранить"
			doc.ToolbarMenu = []Action{{Action: "personal_delete", Target: personalTarget(task), Label: "Удалить задачу…", Style: "destructive", Confirm: "Удалить задачу «" + task.Title + "»? Восстановить её не получится.", ConfirmOK: "Удалить"}}
		}
		status := "todo"
		if task.Started {
			status = "working"
		}
		if task.Done {
			status = "done"
		}
		if returnView != "" {
			back = personalScreen + "~" + returnView
		}
		back += suffix
		doc.Components = []Component{backCrumb(back, "К задачам", doc.Heading), {Type: "form", ID: "personal-task", Fields: []Field{
			{Type: "text", Name: "title", Label: "Название", Value: task.Title},
			{Type: "picker", Name: "project", Label: "Проект", Value: task.Project, Options: options, OptionLabels: labels},
			{Type: "segments", Name: "status", Label: "Статус", Value: status, Options: []string{"todo", "working", "done"}, OptionLabels: []string{"К выполнению", "В работе", "Готово"}},
			{Type: "date", Name: "due", Label: "Срок", Value: task.Due, Hint: "Необязательно"},
		}, Submit: &Action{Action: "personal_save", Target: personalTarget(task), Label: save, Style: "primary"}}}
		return nil
	}
	if part != "" && part != "done" && part != "working" {
		return errors.New("Откройте список дел заново.")
	}
	done := part == "done"
	taskViews(doc, screen)
	doc.Heading = "Трекер"
	if doc.deskLive {
		doc.Heading = "Задачи"
		if project != "" {
			doc.Heading = names[project]
		}
		doc.Tabs = append([]Filter{{ID: wikiScreen, Title: "Страницы"}}, doc.Tabs...)
	}
	for i := range doc.Tabs {
		doc.Tabs[i].ID += suffix
	}
	doc.ActivePanel = screen
	if doc.deskLive {
		wikiNavigation(doc, projects, base, "Все задачи")
	} else {
		doc.PanelTitle = "Проекты"
		doc.Panel = []PanelItem{{ID: base, Title: "Все проекты"}}
		for _, p := range projects {
			doc.Panel = append(doc.Panel, PanelItem{ID: base + "@" + p.ID, Title: p.Name})
		}
		doc.Panel = append(doc.Panel, PanelItem{ID: personalScreen + "~project", Title: "+ Новый проект"})
	}
	viewSuffix := ""
	if part == "working" || part == "done" {
		viewSuffix = "~" + part
	}
	doc.ToolbarActions = []Action{{Action: "$goto", Target: personalScreen + "~new" + viewSuffix + suffix, Label: "Добавить задачу", Style: "primary"}}
	tasks, err := st.PersonalTasks(done)
	if err != nil {
		return err
	}
	filtered := tasks[:0]
	for _, t := range tasks {
		if (project == "" || t.Project == project) && (part != "working" || t.Started) {
			filtered = append(filtered, t)
		}
	}
	tasks = filtered
	if len(tasks) == 0 {
		if done {
			doc.Components = []Component{emptyState("Нет выполненных задач", "Здесь появятся задачи, которые вы отметите как готовые.", "tasks")}
		} else {
			doc.Components = []Component{emptyState("Список пуст", "Добавьте задачу. Достаточно названия.", "tasks")}
		}
		return nil
	}
	today := s.calendarTime().In(time.Local).Format(time.DateOnly)
	for _, t := range tasks {
		group, when := "Без срока", ""
		if t.Due != "" {
			date, _ := time.Parse(time.DateOnly, t.Due)
			when = ruDateShort(date)
			switch {
			case t.Due < today:
				group = "Просрочено"
			case t.Due == today:
				group = "Сегодня"
			default:
				group = "Позже"
			}
		}
		action := Action{Action: "personal_finish", Target: personalTarget(t), Label: "Готово"}
		if done {
			group = "Выполнено"
			action.Action, action.Label = "personal_reopen", "Вернуть"
		}
		n := len(doc.Components)
		if n == 0 || doc.Components[n-1].Title != group {
			doc.Components = append(doc.Components, Component{Type: "section", Title: group})
		}
		section := &doc.Components[len(doc.Components)-1]
		status := "К выполнению"
		if t.Started {
			status = "В работе"
		}
		if done {
			status = "Готово"
		}
		caption := strings.Trim(strings.Join([]string{names[t.Project], status, when}, " · "), " ·")
		section.Children = append(section.Children, Component{Type: "row", Subtitle: t.Title, Caption: caption,
			Actions: []Action{{Action: "$goto", Target: personalScreen + "~edit:" + t.ID + viewSuffix + suffix, Label: "Изменить", Style: "plain"}, action}})
	}
	return nil
}

func (s *Server) personalActions(req actionRequest) (string, error) {
	switch req.Action {
	case "personal_project", "personal_save", "personal_finish", "personal_reopen", "personal_delete":
	default:
		return "", errUnhandled
	}
	id, v, ok := strings.Cut(req.Target, "~")
	version, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !ok || version < 0 || id == "" || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", errors.New("Откройте задачу заново.")
	}
	t := store.PersonalTask{ID: id}
	st := s.eng.Store()
	if req.Action == "personal_project" {
		if version != 0 {
			return "", store.ErrPersonalTaskChanged
		}
		parent := personalScreen
		if req.desk || req.pwa {
			parent = wikiScreen
		}
		return parent + "@" + id, st.CreatePersonalProject(id, req.Params["name"])
	}
	if version > 0 {
		t, err = st.PersonalTask(id)
		if err != nil || t.Version != version {
			return "", store.ErrPersonalTaskChanged
		}
	} else if req.Action != "personal_save" {
		return "", store.ErrPersonalTaskChanged
	}
	base, project, _ := strings.Cut(req.Screen, "@")
	workingView := strings.HasSuffix(base, "~working")
	back := personalScreen
	if workingView {
		back += "~working"
	} else if t.Done {
		back += "~done"
	}
	if project != "" && strings.Trim(project, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == "" {
		back += "@" + project
	}
	switch req.Action {
	case "personal_delete":
		return back, st.DeletePersonalTask(t.ID, t.Version)
	case "personal_save":
		t.Title, t.Due = req.Params["title"], req.Params["due"]
		t.Project = req.Params["project"]
		switch req.Params["status"] {
		case "todo":
			t.Started, t.Done = false, false
		case "working":
			t.Started, t.Done = true, false
		case "done":
			t.Done = true
		case "":
		default:
			return "", errors.New("Выберите статус задачи.")
		}
		back = personalScreen
		switch {
		case t.Done:
			back += "~done"
		case t.Started && workingView:
			back += "~working"
		}
		if t.Project != "" {
			back += "@" + t.Project
		}
	case "personal_finish", "personal_reopen":
		t.Done = req.Action == "personal_finish"
	}
	return back, st.SavePersonalTask(t)
}

// pwaPersonalView разворачивает навигацию личных задач как в Desk.
// Экраны Вики и формы уже приходят с собственным контекстом.
func (s *Server) pwaPersonalView(doc *Document) {
	base, project, _ := strings.Cut(doc.Screen, "@")
	if base != personalScreen && base != personalScreen+"~working" && base != personalScreen+"~done" {
		return
	}
	doc.Heading = "Задачи"
	var projects []store.PersonalProject
	for _, item := range doc.Panel {
		id, ok := strings.CutPrefix(item.ID, base+"@")
		if !ok {
			continue
		}
		projects = append(projects, store.PersonalProject{ID: id, Name: item.Title})
		if id == project {
			doc.Heading = item.Title
		}
	}
	wiki := wikiScreen
	if project != "" {
		wiki += "@" + project
	}
	doc.Tabs = append([]Filter{{ID: wiki, Title: "Страницы"}}, doc.Tabs...)
	wikiNavigation(doc, projects, base, "Все задачи")
}

func restorePersonalPWAForm(doc *Document, req actionRequest) {
	var formID string
	switch req.Action {
	case "personal_save":
		formID = "personal-task"
	case "personal_project":
		formID = "new-project"
	case "desk_wiki_save":
		formID = "wiki-page"
	default:
		return
	}
	for i := range doc.Components {
		part := &doc.Components[i]
		if part.Type != "form" || part.ID != formID || part.Submit == nil {
			continue
		}
		for j := range part.Fields {
			field := &part.Fields[j]
			if value, ok := req.Params[field.Name]; ok {
				field.Value = value
			}
		}
		// Черновик сохраняет ту версию, которую видел человек до ошибки.
		// Новая версия задачи не становится основанием для перезаписи.
		part.Submit.Target = req.Target
	}
}
