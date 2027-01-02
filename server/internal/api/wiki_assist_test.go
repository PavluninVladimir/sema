package api

import (
	"context"
	"strings"
	"testing"
)

func TestWikiAdviceScope(t *testing.T) {
	q := deskQuestion{Op: "wiki_diagram", Screen: wikiScreen + ":view:ABC", Fields: map[string]string{"body": "flowchart LR\nA-->B", "other": "Лишнее"}}
	role, body, status := wikiAdvice(q)
	if !strings.Contains(role, "аналитик") || body != q.Fields["body"] || status != "" {
		t.Fatal(role, body, status)
	}
	q.Op = "wiki_document"
	doc, _, _ := wikiAdvice(q)
	if !strings.Contains(doc, "редактор") || doc == role {
		t.Fatal(doc)
	}
	q.Screen = "inbox"
	if _, data, status := wikiAdvice(q); status == "" || data != "" {
		t.Fatal("неверный экран")
	}
	q.Screen = wikiScreen + ":edit:ABC"
	q.Fields["body"] = strings.Repeat("я", 16001)
	if _, data, status := wikiAdvice(q); status == "" || data != "" {
		t.Fatal("слишком большой фрагмент")
	}
}
func TestWikiAdviceRequiresLocalModel(t *testing.T) {
	s, _ := testServer(t)
	a := s.deskAssist(context.Background(), deskQuestion{Op: "wiki_document", Screen: wikiScreen + ":edit:ABC", Fields: map[string]string{"body": "Проверить документ"}})
	if a.Text != "" || !strings.Contains(a.Status, "модель") {
		t.Fatalf("%+v", a)
	}
}
func TestWikiAdviceSelectedText(t *testing.T) {
	for _, op := range []string{"wiki_shorten", "wiki_clarify"} {
		q := deskQuestion{Op: op, Screen: wikiScreen + ":view:ABC", Fields: map[string]string{"body": "Пример"}}
		if _, data, status := wikiAdvice(q); data != "" || status == "" {
			t.Fatal("неверный режим")
		}
		q.Screen = wikiScreen + ":edit:ABC"
		if instruction, data, status := wikiAdvice(q); data != "Пример" || status != "" || !strings.Contains(instruction, "Markdown") {
			t.Fatal(instruction, data, status)
		}
	}
}

func TestWikiDiagramEditReceivesOnlyCommentAndCells(t *testing.T) {
	q := deskQuestion{
		Op: "wiki_diagram_edit", Screen: wikiScreen + ":view:ABC",
		Fields: map[string]string{
			"body":  `{"comment":"Переименовать участника","object":"a","cells":[{"id":"a","kind":"vertex","label":"Участник","x":0,"y":0}]}`,
			"other": "скрытый текст страницы",
		},
	}
	instruction, body, status := wikiAdvice(q)
	if status != "" || body != q.Fields["body"] || !strings.Contains(instruction, `"operation":"rename"`) {
		t.Fatal(instruction, body, status)
	}
	for _, invalid := range []string{
		`{"comment":"Правка","object":"missing","cells":[]}`,
		`{"comment":"Правка","cells":[],"code":"лишнее"}`,
		`{"comment":"Правка","cells":[{"id":"a","kind":"vertex"},{"id":"a","kind":"edge"}]}`,
	} {
		q.Fields["body"] = invalid
		if _, data, status := wikiAdvice(q); data != "" || status == "" {
			t.Fatalf("принят неверный запрос: %s", invalid)
		}
	}
}
