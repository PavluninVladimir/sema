package store

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// WikiDiagram указывает на блок в конкретной версии страницы. Языки,
// поддерживаемые редакторами, определяет реестр клиента.
type WikiDiagram struct {
	PageID                   string
	Version                  int64
	Title, Project, Language string
	Offset                   int
	ProcessID, Name          string `json:",omitempty"`
	xml                      string // временно, только для редактора; никогда не сериализуется в Diagrams
}

const semaDiagramLanguage = "sema"
const semaDiagramLabel = "Схема Сёмы"

func wikiDiagramLanguage(name string) string {
	switch language := strings.ToLower(name); language {
	case "draw.io", "drawio":
		return semaDiagramLanguage
	default:
		return language
	}
}

var wikiDiagramLabels = map[string]string{
	semaDiagramLanguage: semaDiagramLabel,
	"excalidraw":        "Схема Excalidraw",
	"bpmn":              "Процесс BPMN",
	"mermaid":           "Схема Mermaid",
	"swagger":           "Описание API",
	"openapi":           "Описание API",
}

func wikiLabelMatches(label, query string) bool {
	return strings.Contains(strings.ReplaceAll(strings.ToLower(label), "ё", "е"), strings.ReplaceAll(query, "ё", "е"))
}

func wikiDiagramLabelQuery(query string) bool {
	if query == "" {
		return false
	}
	for _, label := range wikiDiagramLabels {
		if wikiLabelMatches(label, query) {
			return true
		}
	}
	return false
}

// WikiDiagrams использует те же область проекта, поиск и порядок, что WikiPages.
// Текст нужен только при разборе очередной строки запроса.
func (s *Store) WikiDiagrams(project, query string) ([]WikiDiagram, error) {
	return s.wikiDiagrams(project, query, false, 0)
}

func (s *Store) wikiDiagrams(project, query string, onlyBPMN bool, xmlBudget int) ([]WikiDiagram, error) {
	rows, err := s.db.Query("SELECT id,version,title,project,body FROM wiki_pages WHERE (?='' OR project=?) AND (instr(body,'```') OR instr(body,'~~~')) ORDER BY updated DESC,rowid DESC", project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	labelQuery := wikiDiagramLabelQuery(query)
	parser := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
	out := make([]WikiDiagram, 0)
	for rows.Next() {
		var d WikiDiagram
		var body string
		if err := rows.Scan(&d.PageID, &d.Version, &d.Title, &d.Project, &body); err != nil {
			return nil, err
		}
		pageMatches := query == "" || strings.Contains(strings.ToLower(d.Title), query) || strings.Contains(strings.ToLower(body), query)
		if !pageMatches && !labelQuery {
			continue
		}
		if onlyBPMN && !strings.Contains(strings.ToLower(body), "bpmn") {
			continue
		}
		raw := []byte(WikiContent(body))
		tree := parser.Parse(text.NewReader(raw))
		pageStart := len(out)
		// Desk разбирает только прямых потомков корня, без примеров
		// внутри цитат и пунктов списка. Смещение включает YAML и CRLF.
		for node := tree.FirstChild(); node != nil; node = node.NextSibling() {
			block, ok := node.(*ast.FencedCodeBlock)
			if !ok || block.Info == nil {
				continue
			}
			info := bytes.Fields(block.Info.Segment.Value(raw))
			if len(info) == 0 {
				continue
			}
			start := block.Info.Segment.Start
			n := bytes.IndexByte(raw[start:], '\n')
			if n < 0 {
				continue
			}
			d.Language = wikiDiagramLanguage(string(info[0]))
			if !pageMatches && !wikiLabelMatches(wikiDiagramLabels[d.Language], query) {
				continue
			}
			d.Offset = len(body) - len(raw) + start + n + 1
			item := d
			if item.Language == "bpmn" {
				data := bytes.TrimSpace(block.Lines().Value(raw))
				item.ProcessID, item.Name = bpmnProcess(data)
				if onlyBPMN && item.ProcessID != "" && len(data) <= xmlBudget {
					item.xml = string(data)
				}
			}
			if !onlyBPMN || item.ProcessID != "" {
				out = append(out, item)
			}
		}
		if onlyBPMN {
			// Конфликтующие вызовы не расходуют лимит XML. В памяти сверх
			// лимита находится не более одной обрабатываемой страницы.
			page := out[pageStart:]
			counts := make(map[string]int, len(page))
			for _, d := range page {
				counts[d.ProcessID]++
			}
			out = out[:pageStart]
			for _, d := range page {
				if counts[d.ProcessID] != 1 {
					continue
				}
				if len(d.xml) > xmlBudget {
					d.xml = ""
				}
				xmlBudget -= len(d.xml)
				out = append(out, d)
			}
			clear(page[len(out)-pageStart:])
		}
	}
	return out, rows.Err()
}

// Первый процесс непосредственно в definitions. Не загружаем импорты,
// не обрабатываем DTD и не индексируем обрывки повреждённых документов.
func bpmnProcess(data []byte) (string, string) {
	const model = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimSpace(data)))
	var id, name string
	var seenRoot, seenProcess bool
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return id, name
		}
		if err != nil {
			return "", ""
		}
		switch t := token.(type) {
		case xml.Directive:
			return "", ""
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return "", ""
			}
		case xml.StartElement:
			bpmn := t.Name.Space == model || t.Name.Space == ""
			if depth == 0 {
				if seenRoot || !bpmn || t.Name.Local != "definitions" {
					return "", ""
				}
				seenRoot = true
			}
			if depth == 1 && !seenProcess && bpmn && t.Name.Local == "process" {
				seenProcess = true
				for _, a := range t.Attr {
					if a.Name.Space != "" {
						continue
					}
					switch a.Name.Local {
					case "id":
						id = strings.TrimSpace(a.Value)
					case "name":
						name = strings.TrimSpace(a.Value)
					}
				}
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
}

const wikiProcessXMLLimit = 2 << 20

// WikiProcess — адрес вызова. Только редактор получает XML для симуляции.
type WikiProcess struct {
	PageID          string
	Version         int64
	Title, Project  string
	Offset          int
	ProcessID, Name string
	XML             string `json:",omitempty"`
}

func (s *Store) WikiProcesses(includeXML bool) ([]WikiProcess, error) {
	// Владелец видит то же множество проектов, что в корневой Вики.
	budget := 0
	if includeXML {
		budget = wikiProcessXMLLimit
	}
	items, err := s.wikiDiagrams("", "", true, budget)
	if err != nil {
		return nil, err
	}
	out := make([]WikiProcess, 0, len(items))
	for _, d := range items {
		out = append(out, WikiProcess{PageID: d.PageID, Version: d.Version, Title: d.Title, Project: d.Project, Offset: d.Offset, ProcessID: d.ProcessID, Name: d.Name, XML: d.xml})
	}
	return out, nil
}

// В списке страниц показываем тип схемы, не выводя служебный XML или JSON.
// Поиск и редактирование используют исходное содержимое страницы.
func wikiSummary(body string) string {
	body = WikiContent(body)
	if !strings.Contains(body, "```") && !strings.Contains(body, "~~~") && !strings.Contains(body, "](data:image/") {
		return strings.Join(strings.Fields(body), " ")
	}
	var out strings.Builder
	var fence string
	var hidden bool
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trim, fence) && strings.Trim(trim, fence[:1]) == "" {
				fence = ""
				if hidden {
					hidden = false
					continue
				}
			} else if hidden {
				continue
			}
		} else if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			info := strings.TrimLeft(trim, trim[:1])
			fence = trim[:len(trim)-len(info)]
			if fields := strings.Fields(info); len(fields) > 0 {
				if label := wikiDiagramLabels[wikiDiagramLanguage(fields[0])]; label != "" {
					hidden = true
					line = label
				}
			}
		}
		if fence == "" && strings.HasPrefix(trim, "![") && strings.HasSuffix(trim, ")") {
			if alt, _, ok := strings.Cut(trim[2:], "](data:image/"); ok {
				line = alt
			}
		}
		out.WriteString(line)
		out.WriteByte(' ')
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
