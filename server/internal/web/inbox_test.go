package web

import (
	"strings"
	"testing"
)

func TestInboxPreview(t *testing.T) {
	row := Block{Kind: "строка", Style: "mail-inbox-row", Name: "Анна", Title: "<script>unsafe()</script>", GoTo: "msg:12", Caption: "Фрагмент", MetaInline: true}
	group := Block{Kind: "раздел", ID: "digest-people", Children: []Block{row}}
	spam := Block{Kind: "раздел", ID: "spam-groups", Title: "Проверка спама", Children: []Block{{Name: "Другой отправитель", GoTo: "msg:11", Style: row.Style}}}
	s := Screen{Addr: "inbox@home", Blocks: []Block{spam, group}}
	v := s.Inbox()
	if v == nil || v.First == nil || v.First.GoTo != row.GoTo || len(v.Other) != 1 || v.Other[0].ID != spam.ID {
		t.Fatal(v)
	}
	html, err := Render(s)
	if err != nil || !strings.Contains(string(html), "inbox-preview") || strings.Contains(string(html), row.Title) {
		t.Fatalf("preview: %v", err)
	}
	s.Blocks[1].Collapsed = true
	if s.Inbox().First != nil {
		t.Fatal("закрытая группа попала в просмотр")
	}
	s.Blocks = s.Blocks[:1]
	if s.Inbox() != nil {
		t.Fatal("подозрительное письмо попало в просмотр")
	}
	s.Blocks = []Block{group}
	s.SearchQuery = "договор"
	if s.Inbox() != nil {
		t.Fatal("изменена выдача поиска")
	}
	s.SearchQuery = ""
	s.Addr = "msg:12"
	if s.Inbox() != nil {
		t.Fatal("изменена переписка")
	}
}
