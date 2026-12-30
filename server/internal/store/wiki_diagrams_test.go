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

func TestWikiSummaryDiagram(t *testing.T) {
	body := "---\nПоле: 1\n---\nЗаявка\n~~~~bpmn\n<definitions/>\n~~~\n<more/>\n~~~~\nПосле\n```draw.io\n<mxGraphModel/>\n```"
	if got := wikiSummary(body); got != "Заявка Процесс BPMN После Схема draw.io" {
		t.Fatal(got)
	}
	if got := wikiSummary("~~~go\nx := 1\n~~~"); got != "~~~go x := 1 ~~~" {
		t.Fatal(got)
	}
}
