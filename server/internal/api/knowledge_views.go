package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func workToken(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
func parseWorkToken(v string, dst any) error {
	b, e := base64.RawURLEncoding.DecodeString(v)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}
func validateWorkDates(f map[string]string) error {
	day, month := f["day"], f["month"]
	if day != "" {
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			return errors.New("Укажите дату в формате ГГГГ-ММ-ДД.")
		}
	}
	if month != "" {
		if _, err := time.Parse("2006-01", month); err != nil {
			return errors.New("Укажите месяц в формате ГГГГ-ММ.")
		}
		if day != "" && !strings.HasPrefix(day, month+"-") {
			return errors.New("Дата и месяц не совпадают. Измените дату или очистите месяц.")
		}
	}
	return nil
}

func filterTarget(r actionRequest) (string, error) {
	_, project, _ := strings.Cut(r.Screen, "@")
	mode, _, _ := strings.Cut(r.Target, ":")
	if mode != "board" && mode != "list" && mode != "calendar" {
		return "", store.ErrPersonalTaskChanged
	}
	f := map[string]string{}
	for _, key := range []string{"q", "who", "priority", "kind", "wiki", "status", "when", "sort", "group", "day", "month"} {
		if v := strings.TrimSpace(r.Params[key]); v != "" {
			f[key] = v
		}
	}
	if err := validateWorkDates(f); err != nil {
		return "", err
	}
	return hub + mode + ":" + workToken(f) + wikiScope(project), nil
}
func (s *Server) knowledgePage(doc *Document, part, project string, projects []store.PersonalProject) error {
	st := s.eng.Store()
	mode, arg, _ := strings.Cut(part, ":")
	scope := wikiScope(project)
	panel := hub + mode
	if mode == "list" || mode == "board" || mode == "calendar" {
		panel = hub + part
	} else if mode != "access" && mode != "summary" {
		panel = wikiScreen
	}
	wikiNavigation(doc, projects, panel, "Все проекты")
	if mode == "summary" {
		doc.Panel[0].ID = wikiScreen
	}
	doc.ActivePanel = panel + scope
	doc.Tabs = append([]Filter{{ID: wikiScreen, Title: "Вики"}, {ID: personalScreen, Title: "Задачи"}}, projectTabs(doc, project)...)
	for i, tab := range doc.Tabs {
		if arg != "" && (mode == "list" || mode == "board" || mode == "calendar") && (tab.ID == hub+"board" || tab.ID == hub+"list" || tab.ID == hub+"calendar") {
			doc.Tabs[i].ID += ":" + arg
		}
		doc.Tabs[i].ID += scope
	}
	doc.ActiveTab = hub + part + scope
	switch mode {
	case "audit", "shared", "access", "share", "review", "incoming", "retained", "withdrawn":
		return s.sharePage(doc, mode, arg, project)
	case "secrets":
		return s.projectSecretsPage(doc, project, arg)
	case "files":
		return s.projectDocumentPage(doc, project, arg)
	case "import":
		return s.importForm(doc, project)
	case "templates":
		doc.Heading = "Шаблоны"
		for _, name := range []string{"Протокол встречи", "Архитектурное решение", "Инструкция"} {
			workButtons(doc, workGo(wikiScreen+":new:template:"+name+scope, name))
		}
		workButtons(doc, workGo(personalScreen+"~new:template:basic"+scope, "Задача с проверкой"))
		return nil
	case "convert", "compare":
		args := strings.Split(arg, "~")
		t, e := st.PersonalTask(args[0])
		if e != nil || personalTarget(t) != strings.Join(args[:min(2, len(args))], "~") {
			return store.ErrPersonalTaskChanged
		}
		doc.Heading = "Сверка с вики"
		doc.Components = []Component{backCrumb(taskAddr(t.ID), t.Title, doc.Heading)}
		if mode == "convert" && len(args) == 3 {
			i, e := strconv.Atoi(args[2])
			if e != nil || i < 0 || i >= len(t.Checks) {
				return store.ErrPersonalTaskChanged
			}
			doc.Heading = "Преобразовать в подзадачу"
			doc.Components = append(doc.Components, workForm("conversion", t.Checks[i].Text, "knowledge_convert", arg, "Создать подзадачу", workField("assignee", "Исполнитель", t.Assignee), Field{Type: "date", Name: "due", Label: "Срок", Value: t.Due}))
		} else {
			missing, e := st.MissingChecks(t)
			if e != nil {
				return e
			}
			if len(missing) == 0 {
				workRow(doc, "Нет пропущенных пунктов", "")
				return nil
			}
			doc.Components = append(doc.Components, workForm("compare", "Добавить в чек-лист", "knowledge_compare", arg, "Подтвердить", Field{Type: "textarea", Name: "items", Label: "Отсутствующие пункты", Value: strings.Join(missing, "\n")}))
		}
		return nil
	case "history", "versions":
		wiki := mode == "versions"
		doc.Heading = "История"
		list, e := st.WorkHistory(arg, wiki)
		if e != nil {
			return e
		}
		back := taskAddr(arg)
		if wiki {
			back = wikiAddr(arg)
			doc.Heading = "История версий"
		}
		doc.Components = []Component{backCrumb(back, "Назад", doc.Heading)}
		for i, v := range list {
			c := Component{Type: "section", Collapsed: true, Title: fmt.Sprintf("№ %d · %s · %s", v.Version, v.Author, time.Unix(v.Stamp, 0).Format("02.01.2006 15:04")), Caption: v.Title, Children: []Component{{Type: "text", Text: v.Body}}}
			if wiki {
				c.Children[0].Style = "wiki-body"
			}
			if wiki && i > 0 {
				a := workButton("Восстановить", "restore", fmt.Sprintf("%s~%d~%d", arg, list[0].Version, v.Version))
				a.Confirm = "Восстановить редакцию как новую?"
				c.Actions = []Action{a}
			}
			doc.Components = append(doc.Components, c)
		}
		return nil
	case "drafts":
		p, e := st.WikiPage(arg)
		if e != nil {
			return e
		}
		drafts, e := st.Drafts(arg, p.Version)
		if e != nil {
			return e
		}
		doc.Heading = "Поручения"
		doc.Components = []Component{backCrumb(wikiAddr(arg), p.Title, doc.Heading)}
		if len(drafts) == 0 {
			workRow(doc, "Новых поручений нет", "")
			return nil
		}
		form := workForm("drafts", "Выберите поручения", "knowledge_extract", fmt.Sprintf("%s~%d", arg, p.Version), "Создать выбранные")
		for i, d := range drafts {
			k := strconv.Itoa(i)
			form.Fields = append(form.Fields, Field{Type: "toggle", Name: "take" + k, Label: "Создать № " + strconv.Itoa(i+1)}, workField("title"+k, "Пункт", d.Title), workField("who"+k, "Исполнитель", ""), Field{Type: "date", Name: "due" + k, Label: "Срок"})
		}
		doc.Components = append(doc.Components, form)
		return nil
	case "summary", "board", "list", "calendar":
		return s.workList(doc, mode, arg, project, projects)
	}
	return errors.New("Откройте раздел заново.")
}
func (s *Server) workList(doc *Document, mode, arg, project string, projects []store.PersonalProject) error {
	st := s.eng.Store()
	scope := wikiScope(project)
	today := s.calendarTime().In(time.Local).Format(time.DateOnly)
	f := map[string]string{}
	if arg != "" {
		if parseWorkToken(arg, &f) != nil || f == nil {
			return store.ErrPersonalTaskChanged
		}
	}
	if err := validateWorkDates(f); err != nil {
		return err
	}
	q := strings.ToLower(strings.TrimSpace(f["q"]))
	matches := func(v string) bool { return strings.Contains(strings.ToLower(v), q) }
	var all []store.PersonalTask
	for _, d := range []bool{false, true} {
		tasks, e := st.PersonalTasks(d)
		if e != nil {
			return e
		}
		for _, t := range tasks {
			if project == "" || project == t.Project {
				all = append(all, t)
			}
		}
	}
	pages, e := st.WikiPages(project, q)
	if e != nil {
		return e
	}
	links, e := st.WorkLinks()
	if e != nil {
		return e
	}
	linked := map[string]bool{}
	for _, l := range links {
		linked[l.Task] = true
	}
	doc.Heading = map[string]string{"summary": "Проект", "board": "Доска", "list": "Список", "calendar": "Календарь"}[mode]
	doc.ToolbarActions = []Action{workGo(personalScreen+"~new"+scope, "Новая задача"), workGo(hub+"templates"+scope, "Шаблоны")}
	if mode == "summary" {
		for _, p := range projects {
			if p.ID != project {
				continue
			}
			edit := workGo(personalScreen+"~manage"+scope, "Изменить проект")
			if doc.deskLive {
				edit.Style = "primary"
				doc.ToolbarActions = append([]Action{edit}, doc.ToolbarActions...)
			}
			doc.Heading = p.Name
			doc.Subheading = projectOverviewDetails(p.Code, p.Phase, p.Deadline)
			workRow(doc, p.Goal, p.Details)
			owner := projectOverviewFact("Владелец", p.Owner)
			people := projectOverviewDetails(projectOverviewFact("Ответственный", p.Lead), projectOverviewFact("Участники", p.Members))
			if owner == "" {
				owner, people = people, ""
			}
			if owner != "" {
				workRow(doc, owner, people)
			}
			if doc.deskLive && !doc.guest {
				counts, err := st.ProjectCounts(p.ID)
				if err != nil {
					return err
				}
				doc.Components = append(doc.Components, projectCountsSection(counts))
				if !doc.delegated {
					workButtons(doc, workGo(projectSecretsScreen+scope, "Секреты проекта"))
				}
				color, tint := projectOverviewColor(p.MeetingColor)
				doc.Components = append(doc.Components, Component{Type: "row", Subtitle: "Цвет проекта", Caption: color, Tint: tint})
				if fields, err := parseProjectFields(p.CustomFields); err == nil && len(fields) > 0 {
					section := Component{Type: "section", Title: "Дополнительные поля"}
					for _, field := range fields {
						section.Children = append(section.Children, Component{Type: "row", Subtitle: field.Name, Detail: field.Value})
					}
					doc.Components = append(doc.Components, section)
				}
			}
			var n [3]int
			over := 0
			var soon []store.PersonalTask
			for _, t := range all {
				n[workStatus(t)]++
				if !t.Done && t.Due != "" {
					if t.Due < today {
						over++
					} else {
						soon = append(soon, t)
					}
				}
			}
			workRow(doc, fmt.Sprintf("Готово %d%% · Просрочено %d", 100*n[2]/max(len(all), 1), over), fmt.Sprintf("К выполнению %d · В работе %d · Готово %d", n[0], n[1], n[2]))
			sort.SliceStable(soon, func(i, j int) bool { return soon[i].Due < soon[j].Due })
			for _, t := range soon[:min(5, len(soon))] {
				workRow(doc, t.Title, t.Due, workGo(taskAddr(t.ID), "Открыть"))
			}
			for _, page := range pages {
				workRow(doc, page.Title, "Вики", workGo(wikiAddr(page.ID), "Открыть"))
			}
			if doc.deskLive || doc.pwaLive {
				workButtons(doc, workGo(hub+"files"+scope, "Поиск по документам проекта"))
				if err := s.projectMailMaterials(doc, project); err != nil {
					return err
				}
			}
			actions := []Action{workGo(hub+"share:project:"+project, "Материалы проекта"), workGo(hub+"share:dates:"+project, "Опубликовать сроки"), workGo(hub+"access"+scope, "Разрешения")}
			if !doc.deskLive {
				actions = append([]Action{edit}, actions...)
			}
			workButtons(doc, actions...)
			return nil
		}
		return store.ErrPersonalTaskChanged
	}
	if q != "" {
		for _, p := range projects {
			if (project == "" || p.ID == project) && matches(p.Name+" "+p.Code+" "+p.Goal+" "+p.Details) {
				workRow(doc, p.Name, "Проект", workGo(hub+"summary@"+p.ID, "Открыть"))
			}
		}
		for _, p := range pages {
			workRow(doc, p.Title, p.Body, workGo(wikiAddr(p.ID), "Вики"))
		}
	}
	fields := []Field{workField("q", "Поиск", f["q"]), workField("who", "Исполнитель", f["who"]), pick("status", "Статус", f["status"], "", "К выполнению", "В работе", "Готово"), pick("priority", "Приоритет", f["priority"], "", "Низкий", "Средний", "Высокий"), pick("when", "Срок", f["when"], "", "Сегодня", "Просрочено", "Без срока", "Со сроком"), pick("wiki", "Вики", f["wiki"], "", "Есть", "Нет"), pick("kind", "Тип", f["kind"], "", "Задача", "Подзадача"), pick("sort", "Сортировка", f["sort"], "", "Создание", "Срок", "Приоритет"), pick("group", "Группировка", f["group"], "", "Статус", "Срок"), Field{Type: "date", Name: "day", Label: "Дата", Value: f["day"]}, workField("month", "Месяц ГГГГ-ММ", f["month"])}
	for i := range fields {
		if fields[i].Type == "picker" {
			fields[i].OptionLabels = append([]string{"Все"}, fields[i].Options[1:]...)
		}
	}
	doc.Components = append(doc.Components, Component{Type: "section", Title: "Поиск и фильтры", Collapsed: true, Children: []Component{workForm("filters", "", "knowledge_filters", mode, "Применить", fields...)}})
	workButtons(doc, workGo(hub+mode+scope, "Сбросить фильтры"))
	color := ""
	if mode == "calendar" {
		day := f["day"]
		if day == "" {
			day = today
			if f["month"] != "" {
				day = f["month"] + "-01"
			}
		}
		if _, e := time.Parse(time.DateOnly, day); e != nil {
			return e
		}
		if project == "" {
			doc.Heading = "Мой календарь"
		} else {
			doc.Heading = "Календарь проекта"
		}
		todayFilters := maps.Clone(f)
		todayFilters["day"] = today
		delete(todayFilters, "month")
		controls := []Action{workGo(hub+"calendar:"+workToken(todayFilters)+scope, "Сегодня"), workGo(personalScreen+"~new:date:"+day+scope, "Задача на "+day), workGo(hub+"shared", "Общий календарь")}
		if project != "" && (doc.deskLive || doc.pwaLive) {
			for _, pr := range projects {
				if pr.ID == project {
					color = pr.MeetingColor
					break
				}
			}
			label := "Выбрать цвет проекта"
			if color != "" {
				label = "Изменить цвет проекта"
			}
			action := workGo(personalScreen+"~manage"+scope, label)
			action.Value = color
			controls = append(controls, action)
		}
		workButtons(doc, controls...)
	}
	var filtered []store.PersonalTask
	for _, t := range all {
		if mode == "calendar" && project == "" && t.Project != "" && t.Assignee != "" && !strings.EqualFold(t.Assignee, "Я") {
			continue
		}
		text := workCaption(t) + " " + t.Title + " " + t.Details
		for _, c := range t.Checks {
			text += " " + c.Text
		}
		if !matches(text) || f["who"] != "" && !strings.EqualFold(f["who"], t.Assignee) || f["status"] != "" && f["status"] != workStatuses[workStatus(t)] || f["priority"] != "" && f["priority"] != []string{"", "Низкий", "Средний", "Высокий"}[t.Priority] || f["wiki"] != "" && (f["wiki"] == "Есть") != linked[t.ID] || f["kind"] != "" && (f["kind"] == "Задача") != (t.Parent == "") {
			continue
		}
		if mode != "calendar" && (f["day"] != "" && t.Due != f["day"] || f["month"] != "" && !strings.HasPrefix(t.Due, f["month"]+"-")) {
			continue
		}
		switch f["when"] {
		case "Сегодня":
			if t.Due != today {
				continue
			}
		case "Просрочено":
			if t.Done || t.Due == "" || t.Due >= today {
				continue
			}
		case "Без срока":
			if t.Due != "" {
				continue
			}
		case "Со сроком":
			if t.Due == "" {
				continue
			}
		default:
			if mode == "calendar" && t.Due == "" {
				continue
			}
		}
		filtered = append(filtered, t)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if f["sort"] == "Приоритет" {
			return a.Priority > b.Priority
		}
		if f["sort"] == "Срок" || mode == "calendar" {
			if a.Due == "" {
				return false
			}
			return b.Due == "" || a.Due < b.Due
		}
		return a.Number > b.Number
	})
	if mode == "calendar" && f["when"] != "Без срока" {
		filtered, e = s.workMonth(doc, f, scope, filtered, color)
		if e != nil {
			return e
		}
	}
	board := Component{Type: "section", Style: "work-board"}
	for i, key := range workKeys {
		board.Children = append(board.Children, Component{Type: "section", Title: workStatuses[i], Style: "work-column", ID: key, Actions: []Action{workGo(personalScreen+"~new:status:"+key+scope, "Добавить")}})
	}
	groups := map[string]int{}
	for _, t := range filtered {
		index := workStatus(t)
		buttons := []Action{workGo(taskAddr(t.ID), "Открыть")}
		for j, k := range workKeys {
			if j != index {
				buttons = append(buttons, workButton(workStatuses[j], k, personalTarget(t)))
			}
		}
		card := Component{Type: "section", Style: "work-card", ID: t.ID, Title: t.Title, Caption: workCaption(t), Children: []Component{{Type: "button", Actions: buttons}}}
		if mode == "board" {
			board.Children[index].Children = append(board.Children[index].Children, card)
			continue
		}
		group := "Задачи"
		if f["group"] == "Статус" {
			group = workStatuses[index]
		}
		if mode == "calendar" || f["group"] == "Срок" {
			group = t.Due
			if group == "" {
				group = "Без срока"
			}
		}
		i, ok := groups[group]
		if !ok {
			i = len(doc.Components)
			groups[group] = i
			doc.Components = append(doc.Components, Component{Type: "section", Title: group})
		}
		doc.Components[i].Children = append(doc.Components[i].Children, card)
	}
	if mode == "board" {
		doc.Components = append(doc.Components, board)
	} else if len(filtered) == 0 {
		workRow(doc, "Нет подходящих задач", "")
	}
	return nil
}

// Сетка использует существующие компоненты календаря. Для дат задач
// отсутствует промежуточное преобразование в UTC.
func (s *Server) workMonth(doc *Document, f map[string]string, scope string, tasks []store.PersonalTask, color string) ([]store.PersonalTask, error) {
	now := s.calendarTime().In(time.Local)
	month := f["month"]
	if f["day"] != "" {
		month = f["day"][:7]
	}
	if month == "" {
		month = now.Format("2006-01")
	}
	from, e := time.ParseInLocation("2006-01", month, time.Local)
	if e != nil {
		return nil, errors.New("Укажите месяц в формате ГГГГ-ММ.")
	}
	link := func(m, d string) string {
		params := maps.Clone(f)
		params["month"] = m
		params["day"] = d
		return hub + "calendar:" + workToken(params) + scope
	}
	to := from.AddDate(0, 1, 0)
	prev := from.AddDate(0, -1, 0)
	events, err := s.projectEvents(doc, from, to, strings.TrimPrefix(scope, "@"), f["q"])
	if err != nil {
		return nil, err
	}
	grid := calendarGrid(from, to, now, events, true)
	doc.Subheading = grid.Title + doc.Subheading
	workButtons(doc, workGo(link(prev.Format("2006-01"), ""), "‹ Предыдущий месяц"), workGo(link(month, ""), "Весь месяц"), workGo(link(to.Format("2006-01"), ""), "Следующий месяц ›"))
	byDay := map[string][]store.PersonalTask{}
	var selected []store.PersonalTask
	for _, t := range tasks {
		byDay[t.Due] = append(byDay[t.Due], t)
		if f["day"] != "" && t.Due != f["day"] {
			continue
		}
		if f["day"] == "" && f["when"] != "Просрочено" && f["when"] != "Сегодня" && !strings.HasPrefix(t.Due, month+"-") {
			continue
		}
		selected = append(selected, t)
	}
	for i := range grid.Children {
		day := &grid.Children[i]
		if day.ID == "" {
			continue
		}
		day.Actions[0].Target = link(month, day.ID)
		if day.ID == f["day"] {
			day.Level = "selected"
		}
		items := byDay[day.ID]
		for j := range day.Children {
			day.Children[j].Badge = color
			day.Children[j].Style = "project-meeting"
		}
		day.Caption = fmt.Sprintf("%s · задач %d", day.Caption, len(items))
		for _, t := range items[:min(3, len(items))] {
			day.Children = append(day.Children, Component{Title: t.Title, Text: workStatuses[workStatus(t)], Actions: []Action{calendarLink(taskAddr(t.ID), t.Title)}})
		}
	}
	doc.Components = append(doc.Components, grid)
	if color != "" || len(events) > 0 {
		appendProjectMeetings(doc, events, f["day"])
	}
	return selected, nil
}
