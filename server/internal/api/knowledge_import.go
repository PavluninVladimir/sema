package api

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Разрешены только известные операции чтения одной страницы. Произвольный
// инструмент и параметры из формы не передаются в MCP.
var pageReaders = map[string]string{"get_page": "id", "read_page": "id", "wiki_get_page": "id"}

func (s *Server) importForm(doc *Document, project string) error {
	doc.Heading = "Импорт через MCP"
	servers, e := s.eng.Store().MCPServers()
	if e != nil {
		return e
	}
	f := pick("reader", "Источник", "", "")
	f.OptionLabels = []string{"Выберите инструмент"}
	for _, m := range servers {
		if !m.Enabled {
			continue
		}
		for _, tool := range m.Tools {
			if pageReaders[tool] == "" {
				continue
			}
			policy, _ := engine.ClassifyMCP(m, tool)
			if policy != engine.PolicyAllow {
				continue
			}
			f.Options = append(f.Options, workToken([]string{m.Name, tool}))
			f.OptionLabels = append(f.OptionLabels, m.Name+" · "+tool)
		}
	}
	if len(f.Options) == 1 {
		workRow(doc, "Нет разрешённого подключения для чтения страниц", "Подключите MCP и разрешите чтение нужного инструмента в настройках профиля.")
		workButtons(doc, workGo("settings:integrations", "Инструменты профиля"), workGo(wikiScreen+":new"+wikiScope(project), "Создать локально"))
		return nil
	}
	doc.Components = append(doc.Components, workForm("import-material", "", "knowledge_import", project, "Импортировать страницу", f, workField("source", "Идентификатор страницы", ""), workField("title", "Название в вики", "")))
	return nil
}
func (s *Server) importMaterial(r actionRequest) (string, error) {
	var pair []string
	p := r.Params
	source := strings.TrimSpace(p["source"])
	if !r.owner && !r.desk || parseWorkToken(p["reader"], &pair) != nil || len(pair) != 2 || source == "" || strings.TrimSpace(p["title"]) == "" {
		return "", errors.New("Укажите разрешённый источник, страницу и название.")
	}
	name, tool := pair[0], pair[1]
	m, ok := s.eng.Store().MCPServer(name)
	if !ok || !m.Enabled || pageReaders[tool] == "" || !slices.Contains(m.Tools, tool) {
		return "", store.ErrWorkAccess
	}
	policy, _ := engine.ClassifyMCP(m, tool)
	if policy != engine.PolicyAllow {
		return "", store.ErrWorkAccess
	}
	args := map[string]any{pageReaders[tool]: source}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	result := s.eng.RequestMCP(ctx, "wiki", name, tool, args)
	if result.Err != "" || result.PendingID != 0 || strings.TrimSpace(result.Text) == "" {
		return "", errors.New("Не удалось получить страницу. Проверьте подключение и право чтения.")
	}
	key := workToken([]string{name, m.URL, m.Agent, tool, source})
	id, e := s.eng.Store().ImportMaterial(key, store.WikiPage{ID: rand.Text(), Title: p["title"], Project: r.Target, Body: result.Text})
	return wikiAddr(id), e
}
