package api

import (
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const wikiScreen = personalScreen + "~wiki"
const wikiDiagramsScreen = wikiScreen + ":diagrams"

func wikiScope(project string) string {
	if project == "" {
		return ""
	}
	return "@" + project
}

func (s *Server) wikiView(doc *Document, screen, query string) error {
	if !doc.deskLive && !doc.pwaLive {
		return errors.New("Вики доступна владельцу онлайн.")
	}
	st := s.eng.Store()
	projects, err := st.PersonalProjects()
	if err != nil {
		return err
	}
	base, project, _ := strings.Cut(screen, "@")
	part := ""
	if base != wikiScreen {
		var ok bool
		part, ok = strings.CutPrefix(base, wikiScreen+":")
		if !ok || part == "" {
			return errors.New("Откройте Вики заново.")
		}
	}
	doc.Active, doc.Layout = wikiScreen, "read"
	names := map[string]string{"": "Общая база"}
	options, labels := []string{""}, []string{"Общая база"}
	for _, pr := range projects {
		names[pr.ID] = pr.Name
		options = append(options, pr.ID)
		labels = append(labels, pr.Name)
	}
	if _, ok := names[project]; !ok {
		return errors.New("Проект не найден. Откройте Вики заново.")
	}
	scope := wikiScope(project)
	if base == wikiDiagramsScreen {
		diagrams, err := st.WikiDiagrams(project, query)
		if err != nil {
			return err
		}
		doc.Heading, doc.ActivePanel = "Схемы", screen
		doc.Wiki = &wikiWorkspace{Project: project, Diagrams: diagrams}
		wikiNavigation(doc, projects, wikiDiagramsScreen, "Все схемы")
		return nil
	}
	wikiPanel(doc, projects)
	back := wikiScreen + scope
	doc.ActivePanel = back
	if doc.deskLive || doc.pwaLive {
		doc.Wiki = &wikiWorkspace{Project: project}
		if part == "" {
			if err := s.wikiTree(doc, store.WikiPage{Project: project}, false); err != nil {
				return err
			}
		}
	}
	switch {
	case part == "":
		doc.Heading = "База знаний"
		if project != "" {
			doc.Heading = names[project]
		}
		doc.ToolbarActions = []Action{{Action: "$goto", Target: wikiScreen + ":new" + scope, Label: "Новая страница", Style: "primary"}}
		doc.Tabs = []Filter{{ID: back, Title: "Страницы"}, {ID: personalScreen + scope, Title: "Задачи"}}
		for _, tab := range projectTabs(doc, project) {
			tab.ID += scope
			doc.Tabs = append(doc.Tabs, tab)
		}
		doc.ToolbarActions = append(doc.ToolbarActions, calendarLink(hub+"templates"+scope, "Шаблоны"), workGo(hub+"import"+scope, "Импорт через MCP"))
		doc.ActiveTab = back
		pages, err := st.WikiPages(project, query)
		if err != nil {
			return err
		}
		if doc.pwaLive {
			doc.Searchable, doc.SearchHint = true, "Поиск по страницам"
		} else {
			doc.Components = []Component{{Type: "text", Style: "wiki-search", Text: query}}
		}
		if len(pages) == 0 {
			empty := emptyState("Пока нет страниц", "Создайте первую страницу. Здесь можно хранить решения, инструкции и заметки.", "book-open")
			if query != "" {
				empty = emptyState("Ничего не найдено", "Измените запрос или очистите поиск.", "search")
			}
			doc.Components = append(doc.Components, empty)
			return nil
		}
		section := Component{Type: "section", Title: "Страницы · " + strconv.Itoa(len(pages))}
		for _, p := range pages {
			section.Children = append(section.Children, Component{Type: "row", Subtitle: pageLabel(p), Caption: p.Body, Meta: names[p.Project] + " · " + time.Unix(p.Updated, 0).Format("02.01.2006 15:04"), Actions: []Action{calendarLink(wikiScreen+":view:"+p.ID+scope, "Открыть"), wikiDeleteButton(p)}})
		}
		doc.Components = append(doc.Components, section)
	case strings.HasPrefix(part, "new:") || part == "new" || strings.HasPrefix(part, "edit:") || strings.HasPrefix(part, "view:"):
		p := store.WikiPage{ID: rand.Text(), Project: project}
		doc.Heading = "Новая страница"
		if strings.HasPrefix(part, "new:") {
			kind, id, _ := strings.Cut(strings.TrimPrefix(part, "new:"), ":")
			switch kind {
			case "task":
				t, e := st.PersonalTask(id)
				if e != nil {
					return e
				}
				p.Title = t.Title
				p.Project = t.Project
			case "child":
				parent, e := st.WikiPage(id)
				if e != nil {
					return e
				}
				p.Parent = id
				p.Project = parent.Project
			case "template":
				p.Title = id
				p.Body = wikiTemplates[id]
			}
		} else if part != "new" {
			_, id, _ := strings.Cut(part, ":")
			p, err = st.WikiPage(id)
			if err != nil || project != "" && p.Project != project {
				return errors.New("Страница не найдена. Вернитесь в Вики.")
			}
			if strings.HasPrefix(part, "view:") {
				doc.Heading, doc.Subheading = p.Title, names[p.Project]+" · "+time.Unix(p.Updated, 0).Format("02.01.2006 15:04")
				doc.ToolbarActions = []Action{calendarLink(wikiScreen+":edit:"+p.ID+scope, "Изменить"), wikiDeleteButton(p)}
				body := store.WikiContent(p.Body)
				if strings.TrimSpace(body) == "" {
					body = "У страницы пока нет текста. Нажмите «Изменить», чтобы добавить его."
				}
				doc.Components = []Component{backCrumb(back, "К страницам", doc.Heading), {Type: "text", Style: "wiki-body", Text: body}}
				if doc.Wiki != nil {
					if err := s.wikiTree(doc, p, false); err != nil {
						return err
					}
				}
				return s.pageExtras(doc, p)
			}
			doc.Heading = "Изменить страницу"
			back = wikiScreen + ":view:" + p.ID + scope
		}
		if doc.Wiki != nil {
			if err := s.wikiTree(doc, p, true); err != nil {
				return err
			}
		}
		doc.Components = []Component{backCrumb(back, "Назад", doc.Heading), {Type: "form", ID: "wiki-page", Fields: []Field{
			{Type: "text", Name: "title", Label: "Название", Value: p.Title},
			{Type: "picker", Name: "project", Label: "Где сохранить", Value: p.Project, Options: options, OptionLabels: labels},
			{Type: "textarea", Name: "body", Label: "Содержание", Value: p.Body},
		}, Submit: &Action{Action: "desk_wiki_save", Target: p.ID + "~" + strconv.FormatInt(p.Version, 10), Label: "Сохранить", Style: "primary"}}}
		parents := pick("parent", "Родитель", p.Parent, "")
		parents.OptionLabels = []string{"Без родителя"}
		pages, e := st.WikiPages(p.Project, "")
		if e != nil {
			return e
		}
		for _, v := range pages {
			if v.ID != p.ID && v.Project == p.Project {
				parents.Options = append(parents.Options, v.ID)
				parents.OptionLabels = append(parents.OptionLabels, v.Title)
			}
		}
		doc.Components[1].Fields = append(doc.Components[1].Fields, parents, Field{Type: "toggle", Name: "favorite", Label: "В избранном", Value: strconv.FormatBool(p.Favorite)})
	default:
		return errors.New("Откройте Вики заново.")
	}
	return nil
}

func (s *Server) saveWiki(req actionRequest) (string, error) {
	if req.Action != "desk_wiki_save" || !(req.desk || req.pwa && (strings.HasPrefix(req.Screen, wikiScreen+":edit:") || strings.HasPrefix(req.Screen, wikiScreen+":new"))) {
		return "", errUnhandled
	}
	id, v, ok := strings.Cut(req.Target, "~")
	version, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !ok || version < 0 || len(id) != 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", store.ErrWikiConflict
	}
	p := store.WikiPage{ID: id, Version: version, Title: req.Params["title"], Body: req.Params["body"], Project: req.Params["project"]}
	if version > 0 {
		old, e := s.eng.Store().WikiPage(id)
		if e != nil {
			return "", e
		}
		p.Parent = old.Parent
		p.Favorite = old.Favorite
	}
	if v, ok := req.Params["parent"]; ok {
		p.Parent = v
		p.Favorite = truthy(req.Params["favorite"])
	}
	base, _, _ := strings.Cut(req.Screen, "@")
	task := ""
	if version == 0 {
		task, _ = strings.CutPrefix(base, wikiScreen+":new:task:")
		if task == base {
			task = ""
		}
	}
	if err := s.eng.Store().SaveWikiLinked(p, task); err != nil {
		return "", err
	}
	return wikiScreen + ":view:" + p.ID + wikiScope(p.Project), nil
}

func deskMemoryScreen(name string) bool {
	return name == "memory" || strings.HasPrefix(name, "memory:") || strings.HasPrefix(name, "memory@") || strings.HasPrefix(name, "memory~")
}
func wikiPanel(doc *Document, projects []store.PersonalProject) {
	wikiNavigation(doc, projects, wikiScreen, "Все страницы")
}
func wikiNavigation(doc *Document, projects []store.PersonalProject, base, label string) {
	doc.PanelTitle = "Вики"
	doc.Panel = []PanelItem{{ID: base, Title: label}, {ID: "memory", Title: "Память"}}
	if doc.deskLive || doc.pwaLive {
		doc.Panel = append(doc.Panel, PanelItem{ID: todayScreen, Title: "Сегодня"})
	}
	for _, pr := range projects {
		doc.Panel = append(doc.Panel, PanelItem{ID: base + "@" + pr.ID, Title: pr.Name, Group: "Проекты", Meta: pr.MeetingColor})
	}
	doc.Panel = append(doc.Panel, PanelItem{ID: personalScreen + "~project", Title: "+ Новый проект", Group: "Проекты"})
}
