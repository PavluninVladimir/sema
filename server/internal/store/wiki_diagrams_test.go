package store

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestWikiBPMNRejectsInvalidOrExternalXML(t *testing.T) {
	for _, raw := range []string{
		`<definitions><process id="one"/>`,
		`<definitions><process id="one"/></definitions><extra/>`,
		`<!DOCTYPE definitions SYSTEM "https://example.invalid/x"><definitions><process id="one"/></definitions>`,
		`<definitions><extension><process id="nested"/></extension></definitions>`,
		`<definitions><process xmlns="urn:other" id="foreign"/></definitions>`,
		`<definitions><process/><process id="second"/></definitions>`,
	} {
		if id, _ := bpmnProcess([]byte(raw)); id != "" {
			t.Errorf("%s: %q", raw, id)
		}
	}
}

func TestWikiProcessesXMLBudget(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "process.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	data := `<definitions><process id="one"><documentation>` + strings.Repeat("ж", 61000) + `</documentation></process></definitions>`
	for i := 0; i < 19; i++ {
		if err := s.SaveWikiPage(WikiPage{ID: strconv.Itoa(i), Title: "Схема", Body: "~~~bpmn\n" + data + "\n~~~"}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.WikiProcesses(true)
	if err != nil || len(items) != 19 {
		t.Fatal(len(items), err)
	}
	total := 0
	for _, p := range items {
		if p.ProcessID != "one" || (p.XML != "" && p.XML != data) {
			t.Fatal("incomplete record", p.PageID)
		}
		total += len(p.XML)
	}
	if total > 2<<20 || total+len(data) <= 2<<20 {
		t.Fatalf("budget %d", total)
	}
}

func TestWikiSummaryEmbeddedImage(t *testing.T) {
	body := "До\n\n![Вики проекта](data:image/jpeg;base64,/9j/4AAQ)\n\nПосле"
	if got := wikiSummary(body); got != "До Вики проекта После" {
		t.Fatal(got)
	}
}

func TestWikiSummaryDiagram(t *testing.T) {
	body := "---\nПоле: 1\n---\nЗаявка\n~~~~bpmn\n<definitions/>\n~~~\n<more/>\n~~~~\nПосле\n```draw.io\n<mxGraphModel/>\n```"
	if got := wikiSummary(body); got != "Заявка Процесс BPMN После Схема Сёмы" {
		t.Fatal(got)
	}
	if got := wikiSummary("~~~sema\n{\"version\":1}\n~~~"); got != "Схема Сёмы" {
		t.Fatal(got)
	}
	if got := wikiSummary("~~~go\nx := 1\n~~~"); got != "~~~go x := 1 ~~~" {
		t.Fatal(got)
	}
}

func TestWikiSemaDiagramsKeepLegacyContentAndSearchByLabel(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "wiki.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bodies := map[string]string{
		"old":   "~~~drawio\n<mxGraphModel/>\n~~~",
		"new":   "~~~sema\n{\"version\":1}\n~~~",
		"other": "~~~bpmn\n<definitions/>\n~~~",
	}
	for id, body := range bodies {
		if err := s.SaveWikiPage(WikiPage{ID: id, Title: "Проект " + id, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.WikiDiagrams("", "схема семы")
	if err != nil || len(items) != 2 {
		t.Fatalf("каталог: %+v (%v)", items, err)
	}
	for _, item := range items {
		if item.Language != "sema" {
			t.Fatalf("формат в каталоге: %q", item.Language)
		}
		page, err := s.WikiPage(item.PageID)
		if err != nil || page.Body != bodies[item.PageID] || page.Body[item.Offset] == '~' {
			t.Fatalf("исходный блок: %+v (%v)", page, err)
		}
	}
	pages, err := s.WikiPages("", "Схема Сёмы")
	if err != nil || len(pages) != 2 {
		t.Fatalf("страницы: %+v (%v)", pages, err)
	}
	for _, page := range pages {
		if page.Body != "Схема Сёмы" {
			t.Fatalf("анонс: %q", page.Body)
		}
	}
}
