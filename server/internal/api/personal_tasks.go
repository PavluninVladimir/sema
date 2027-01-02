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
	if strings.HasPrefix(address, "hub:") {
		// Внутри адреса подтверждения ~ разделяет параметры выдачи.
		part, returnView = address, ""
	}
	dayBack := (doc.deskLive || doc.pwaLive) && project == "" && todayReturn(screen) != "" && (strings.HasPrefix(part, "edit:") || strings.HasPrefix(part, "new:date:"))
	if returnView != "" && !dayBack && ((returnView != "working" && returnView != "done") ||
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
	if (doc.deskLive || doc.pwaLive) && project == "" && (part == "today" || strings.HasPrefix(part, "today:")) {
		return s.todayPage(doc, part, projects)
	}
	newTask := part == "new" || strings.HasPrefix(part, "new:")
	if doc.deskLive || doc.pwaLive && newTask {
		// В форме создания задачи сохраняем проект и навигацию в обоих клиентах.
		wikiNavigation(doc, projects, personalScreen, "Все задачи")
		doc.ActivePanel = personalScreen + suffix
	}
	if part == "project" || part == "manage" {
		return projectForm(doc, projects, project)
	}
	if strings.HasPrefix(part, "hub:") {
		return s.knowledgePage(doc, strings.TrimPrefix(part, "hub:"), project, projects)
	}
	if newTask || strings.HasPrefix(part, "edit:") {
		task := store.PersonalTask{ID: rand.Text(), Project: project, Priority: 2}
		doc.Heading = "Новая задача"
		back := personalScreen
		save := "Добавить"
		if strings.HasPrefix(part, "new:") {
			kind, value, _ := strings.Cut(strings.TrimPrefix(part, "new:"), ":")
			switch kind {
			case "parent":
				parent, e := st.PersonalTask(value)
				if e != nil || parent.Parent != "" {
					return store.ErrPersonalTaskChanged
				}
				task.Parent = value
				task.Project = parent.Project
				task.Assignee = parent.Assignee
				task.Due = parent.Due
				doc.Heading = "Новая подзадача"
			case "date":
				task.Due = value
			case "status":
				task.Started = value == "working"
				task.Done = value == "done"
			case "page":
				p, e := st.WikiPage(value)
				if e != nil {
					return e
				}
				task.Project = p.Project
				task.Title = p.Title
			case "template":
				task.Details = "Цель\n\nРезультат\n"
				task.Checks = []store.CheckItem{{Text: "Уточнить требования"}, {Text: "Проверить результат"}}
			}
		} else if part != "new" {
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
		backLabel := "К задачам"
		if dayBack {
			backLabel = "К обзору дня"
		}
		if page, ok := strings.CutPrefix(part, "new:page:"); ok {
			back, backLabel = wikiAddr(page), "К странице"
		} else if strings.HasPrefix(part, "new:parent:") {
			back, backLabel = taskAddr(task.Parent), "К родительской задаче"
		}
		doc.Components = []Component{backCrumb(back, backLabel, doc.Heading), {Type: "form", ID: "personal-task", Fields: []Field{
			{Type: "text", Name: "title", Label: "Название", Value: task.Title},
			{Type: "picker", Name: "project", Label: "Проект", Value: task.Project, Options: options, OptionLabels: labels},
			{Type: "segments", Name: "status", Label: "Статус", Value: status, Options: []string{"todo", "working", "done"}, OptionLabels: []string{"К выполнению", "В работе", "Готово"}},
			{Type: "date", Name: "due", Label: "Срок", Value: task.Due, Hint: "Необязательно"},
		}, Submit: &Action{Action: "personal_save", Target: personalTarget(task), Label: save, Style: "primary"}}}
		if task.Cancelled {
			doc.Components[1].Fields[2].OptionLabels[2] = "Отменено"
		}
		if err := s.signalFields(doc, task); err != nil {
			return err
		}
		return s.taskExtras(doc, task)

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
	if !doc.deskLive && !doc.pwaLive {
		doc.Tabs = append(doc.Tabs, Filter{ID: wikiScreen, Title: "Вики"})
	}
	doc.Tabs = append(doc.Tabs, projectTabs(doc, project)...)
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
	signals, err := st.PersonalSignals()
	if err != nil {
		return err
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
			if t.Cancelled {
				status = "Отменено"
			}
		}
		caption := strings.Trim(strings.Join([]string{names[t.Project], status, when}, " · "), " ·")
		actions := []Action{{Action: "$goto", Target: personalScreen + "~edit:" + t.ID + viewSuffix + suffix, Label: "Изменить", Style: "plain"}, action}
		if ss := signals[t.ID]; len(ss) > 0 {
			caption += " · " + signalLabel(ss[0])
			if len(ss) > 1 {
				caption += " · ещё " + strconv.Itoa(len(ss)-1)
			}
			if ss[0].Fired > 0 {
				target := strconv.FormatInt(ss[0].ID, 10)
				actions = append(actions, Action{Action: "personal_signal_stop", Target: target, Label: "Подтвердить"}, Action{Action: "personal_signal_later", Target: target, Label: "Через 5 минут"})
			}
		}
		meta := ""
		if (doc.deskLive || doc.pwaLive) && t.Priority == 3 {
			meta = "Высокий приоритет"
		}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: t.Title, Caption: caption, Meta: meta, Actions: actions})
	}
	return nil
}

func (s *Server) personalActions(req actionRequest) (string, error) {
	switch req.Action {
	case "personal_signal_stop", "personal_signal_later":
		id, err := req.one()
		if err != nil {
			return "", err
		}
		var until int64
		if req.Action == "personal_signal_later" {
			until = time.Now().Add(5 * time.Minute).Unix()
		}
		return req.Screen, s.eng.Store().SettleSignal(id, until)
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
		parent := personalScreen
		if req.desk || req.pwa {
			parent = wikiScreen
		}
		if _, ok := req.Params["phase"]; ok {
			color, present := req.Params["meeting_color"]
			if !present && version > 0 {
				projects, err := st.PersonalProjects()
				if err != nil {
					return "", err
				}
				for _, pr := range projects {
					if pr.ID == id {
						color = pr.MeetingColor
						break
					}
				}
			}
			if !validProjectColor(color) {
				return "", errors.New("Выберите цвет из палитры проекта.")
			}
			fields, err := normalizeProjectFields(req.Params["custom_fields"])
			if err != nil {
				return "", err
			}
			return parent + "@" + id, st.SaveProject(store.PersonalProject{MeetingColor: color, CustomFields: fields, ID: id, Version: version, Name: req.Params["name"], Code: req.Params["code"], Owner: req.Params["owner"], Lead: req.Params["lead"], Goal: req.Params["goal"], Details: req.Params["details"], Deadline: req.Params["deadline"], Phase: req.Params["phase"], Members: req.Params["members"]})
		}
		if version != 0 {
			return "", store.ErrPersonalTaskChanged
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
	if target := todayReturn(req.Screen); (req.desk || req.pwa) && target != "" {
		back = target
	}
	switch req.Action {
	case "personal_delete":
		return back, st.DeletePersonalTask(t.ID, t.Version)
	case "personal_save":
		t.Title, t.Due = req.Params["title"], req.Params["due"]
		t.NewSignal, err = s.parseSignal(req.Params, t.Due)
		if err != nil {
			return "", err
		}
		t.Project = req.Params["project"]
		if v, ok := req.Params["reminder"]; ok {
			t.Reminder = v
			t.Zone = s.eng.Timezone()
			if v == "" {
				t.Zone = ""
			}
		}
		if v, ok := req.Params["priority"]; ok {
			t.Priority, _ = strconv.Atoi(v)
		}
		if v, ok := req.Params["details"]; ok {
			t.Details = v
		}
		if v, ok := req.Params["assignee"]; ok {
			t.Assignee = v
		}
		if v, ok := req.Params["checks"]; ok {
			t.Checks = parseChecks(v)
		}
		if c := strings.TrimSpace(req.Params["comment"]); c != "" {
			t.Comments += s.calendarTime().Format("02.01.2006 15:04") + " · Я · " + c + "\n"
		}
		if version == 0 {
			base, _, _ := strings.Cut(req.Screen, "@")
			if parent, ok := strings.CutPrefix(base, personalScreen+"~new:parent:"); ok {
				t.Parent = parent
			}
		}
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
		if !t.Done {
			t.Started = true
		}
	}
	stay := req.desk && req.Action == "personal_save" && req.Params["stay_on_task"] == "1" && strings.TrimSpace(req.Params["comment"]) != ""
	if version == 0 {
		base, _, _ := strings.Cut(req.Screen, "@")
		if page, ok := strings.CutPrefix(base, personalScreen+"~new:page:"); ok {
			dest := wikiAddr(page)
			if stay {
				dest = taskAddr(id)
			}
			return dest, st.SaveTaskLinked(t, page)
		}
	}
	if t.Parent != "" && version == 0 {
		back = taskAddr(t.Parent)
	}
	if target := todayReturn(req.Screen); (req.desk || req.pwa) && target != "" {
		back = target
	}
	if stay {
		back = taskAddr(id)
		if version > 0 && (base == back || strings.HasPrefix(base, back+"~")) {
			back = req.Screen
		} else if day := todayReturn(req.Screen); day != "" {
			back += strings.TrimPrefix(day, personalScreen)
		} else if t.Project != "" {
			back += "@" + t.Project
		}
	}
	return back, st.SavePersonalTask(t)
}

// pwaPersonalView разворачивает навигацию личных задач как в приложении на Mac.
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
