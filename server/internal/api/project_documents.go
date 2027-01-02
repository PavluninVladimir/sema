package api

import (
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type projectResult struct {
	token, project, query string
	expires               time.Time
	result                engine.ProjectResponse
}

// Запрос и ответ не попадают в адрес, историю экранов или постоянное хранилище.
type projectResultCache struct {
	sync.Mutex
	entries [8]projectResult
	next    int
}

func (c *projectResultCache) put(project, query string, result engine.ProjectResponse) string {
	c.Lock()
	defer c.Unlock()
	token := rand.Text()
	c.entries[c.next] = projectResult{token, project, query, time.Now().Add(10 * time.Minute), result}
	c.next = (c.next + 1) % len(c.entries)
	return token
}

func (c *projectResultCache) get(project, token string) (projectResult, bool) {
	c.Lock()
	defer c.Unlock()
	for i, r := range c.entries {
		if !time.Now().Before(r.expires) {
			c.entries[i] = projectResult{}
			continue
		}
		if r.project == project && r.token == token {
			return r, true
		}
	}
	return projectResult{}, false
}

func (s *Server) projectDocumentAction(r actionRequest) (string, error) {
	base, project, ok := strings.Cut(r.Screen, "@")
	if !r.owner || !(r.desk || r.pwa) || !ok || project == "" || !(base == hub+"files" || strings.HasPrefix(base, hub+"files:")) {
		return "", store.ErrWorkAccess
	}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	addr := hub + "files" + wikiScope(project)
	if r.Action == "knowledge_project_file" {
		id, err := r.one()
		if err != nil || id <= 0 {
			return "", store.ErrWorkAccess
		}
		if err = s.eng.ImportProjectDocument(ctx, project, id); err != nil {
			return "", err
		}
		return addr, nil
	}
	if r.Action != "knowledge_project_query" || r.Target != project {
		return "", store.ErrWorkAccess
	}
	q := strings.TrimSpace(r.Params["query"])
	ask := r.Params["ask"] == "true" || r.Params["ask"] == "on" || r.Params["ask"] == "1"
	result, err := s.eng.QueryProjectDocuments(ctx, project, q, ask)
	if err != nil {
		return "", err
	}
	token := s.projectResults.put(project, q, result)
	return hub + "files:answer~" + token + wikiScope(project), nil
}

func (s *Server) projectDocumentPage(doc *Document, project, arg string) error {
	if project == "" || (!doc.deskLive && !doc.pwaLive) || doc.guest {
		return store.ErrWorkAccess
	}
	scope := wikiScope(project)
	doc.Heading = "Документы проекта"
	doc.ToolbarActions = []Action{workGo(hub+"summary"+scope, "К проекту")}
	mode, tail, _ := strings.Cut(arg, "~")
	name, total, indexed, err := s.eng.Store().DocumentCounts(project)
	if err != nil {
		return err
	}
	doc.Components = append(doc.Components, Component{Type: "row", Style: "library-heading", Subtitle: name, Caption: fmt.Sprintf("Файлов · %d     В базе знаний · %d", total, indexed)})
	var search Component
	if mode == "choose" {
		doc.Heading = "Из хранилища"
		doc.ToolbarActions = []Action{workGo(hub+"files"+scope, "К документам проекта")}
		workRow(doc, "Word, Excel и PDF", "Связываем оригинал. Если текста ещё нет, Сёма попробует прочитать его на сервере.")
	} else {
		doc.ToolbarActions = append(doc.ToolbarActions, workGo(hub+"files:choose"+scope, "Из хранилища"))
		var r projectResult
		var ok bool
		if mode == "answer" {
			r, ok = s.projectResults.get(project, tail)
			if ok {
				current, err := s.eng.Store().ProjectEvidenceCurrent(project, r.result.Evidence)
				if err != nil {
					return err
				}
				if !current {
					r = projectResult{}
					ok = false
				}
			}
		}
		search = workForm("search-documents-"+project, "Спросить Сёму по материалам проекта", "knowledge_project_query", project, "Найти",
			workField("query", "Слова из документа", r.query), Field{Type: "toggle", Name: "ask", Label: "Составить ответ по найденному", Hint: "Только доверенная локальная модель."})
		search.Style = "library-search"
		if mode == "answer" {
			doc.Components = append(doc.Components, search)
			if !ok {
				workRow(doc, "Результат устарел", "Повторите поиск после изменения файлов или связей.")
				return nil
			}
			if r.result.Notice != "" {
				workRow(doc, r.result.Notice, "")
			}
			if r.result.Answer != "" {
				doc.Components = append(doc.Components, Component{Type: "text", Text: r.result.Answer})
			}
			if len(r.result.Evidence) == 0 {
				workRow(doc, "Совпадений нет", "Попробуйте другие слова или проверьте, извлечён ли текст из файла.")
			}
			var originals []Component
			for i, item := range r.result.Evidence {
				title := fmt.Sprintf("[%d] %s", i+1, item.Title)
				workRow(doc, title, "", Action{Action: "$file", Target: item.Ref, Label: "Открыть оригинал"})
				doc.Components = append(doc.Components, Component{Type: "text", Text: item.Body})
				originals = append(originals, projectOriginal(item.Title, item.Ref))
			}
			projectDownloads(doc, originals)
			workButtons(doc, workGo(hub+"files"+scope, "Все документы проекта"))
			return nil
		}
	}
	if mode != "choose" {
		doc.Components = append(doc.Components, Component{Type: "row", Style: "library-upload", Subtitle: "Word, Excel или PDF", Caption: "Оригинал будет доступен в проекте и в разделе «Файлы»."})
		tabs := Component{Type: "button", Style: "library-tabs"}
		for _, tab := range [][2]string{{"", "Все документы"}, {"mail", "Из почты"}, {"ready", "В базе знаний"}, {"pending", "Только файлы"}} {
			target := hub + "files"
			if tab[0] != "" {
				target += ":" + tab[0]
			}
			a := workGo(target+scope, tab[1])
			if mode == tab[0] || mode == "linked" && tab[0] == "" {
				a.Style = "primary"
			}
			tabs.Actions = append(tabs.Actions, a)
		}
		doc.Components = append(doc.Components, tabs)
	}
	var before int64
	if tail != "" {
		id, err := strconv.ParseInt(tail, 10, 64)
		if err != nil || id <= 0 {
			return store.ErrWorkAccess
		}
		before = id
	}
	files, err := s.eng.Store().ProjectDocuments(project, mode, before)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		workRow(doc, "Нет документов", "Выберите файл из хранилища или вложение в почте.")
		workButtons(doc, workGo("files", "Файлы"), workGo("inbox", "Почта"))
	} else {
		doc.Components = append(doc.Components, Component{Type: "row", Style: "library-columns", Subtitle: "Название", Caption: "Связано с", Meta: "База знаний"})
	}
	for _, file := range files[:min(20, len(files))] {
		id := strconv.FormatInt(file.ID, 10)
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(file.Name)), ".")
		caption := strings.ToUpper(ext)
		if file.Size > 0 {
			caption = humanBytes(file.Size)
		}
		source := "Хранилище"
		if file.FromMail {
			source = "Из почты"
		}
		actions := []Action{{Action: "$file", Target: id, Label: "Открыть оригинал"}}
		if file.Mail != 0 {
			source = projectSubject(file.Subject)
			actions = append(actions, workGo("msg:"+strconv.FormatInt(file.Mail, 10), "К письму"))
		}
		item := Component{Type: "row", Style: "library-" + ext, Subtitle: file.Name, Caption: caption, Meta: source, Actions: actions}
		if mode == "choose" {
			item.Actions = append(item.Actions, workButton("Добавить в проект", "project_file", id))
		} else if !file.Indexed {
			item.Actions = append(item.Actions, workButton("Извлечь текст", "project_file", id))
		} else {
			item.Badges = []Badge{{Text: "В базе знаний", Level: LevelOK}}
		}
		doc.Components = append(doc.Components, item)
	}
	if mode != "choose" {
		doc.Components = append(doc.Components, search)
	}
	if len(files) > 20 {
		if mode == "" {
			mode = "linked"
		}
		workButtons(doc, workGo(hub+"files:"+mode+"~"+strconv.FormatInt(files[19].ID, 10)+scope, "Следующие документы"))
	}
	return nil
}

func projectOriginal(name, id string) Component {
	return Component{Type: "row", Subtitle: name, Actions: []Action{{Action: "$file", Target: id, Label: "Сохранить оригинал"}}}
}
func projectDownloads(doc *Document, rows []Component) {
	if doc.deskLive && len(rows) > 0 {
		doc.Components = append(doc.Components, Component{Type: "section", ID: "mail-parts-project", Style: "mail-parts", Title: "Сохранить оригиналы", Children: rows, Expanded: true})
	}
}
