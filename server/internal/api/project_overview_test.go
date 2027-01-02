package api

import (
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskProjectOverviewRendersCountsAndSkipsMissingFacts(t *testing.T) {
	s, st := testServer(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p := store.PersonalProject{ID: "WORK", Name: "Проект", Code: "ABC", Phase: "В работе", Owner: "Я", Members: "Команда"}
	must(st.SaveProject(p))
	must(st.SavePersonalTask(store.PersonalTask{ID: "T", Title: "Задача", Project: p.ID}))
	must(st.SaveWikiPage(store.WikiPage{ID: "W", Title: "Страница", Project: p.ID}))
	f := &store.Attachment{Filename: "таблица.xlsx", Extracted: "содержимое"}
	must(st.InsertAttachment(f))
	must(st.IndexProjectDocument(p.ID, f, f.Extracted))
	doc := &Document{deskLive: true}
	// The summary counts the project, even when a list search shows no rows.
	must(s.workList(doc, "summary", workToken(map[string]string{"q": "нет такого совпадения"}), p.ID, []store.PersonalProject{p}))
	if doc.Subheading != "ABC · В работе" {
		t.Fatalf("subheading: %q", doc.Subheading)
	}
	var section *Component
	var owner string
	for i, c := range doc.Components {
		if c.Title == "Материалы проекта" {
			section = &doc.Components[i]
		}
		if c.Subtitle == "Владелец · Я" {
			owner = c.Caption
		}
	}
	if owner != "Участники · Команда" {
		t.Fatalf("project owner row: %q", owner)
	}
	if section == nil || len(section.Children) != 3 {
		t.Fatalf("counts were not rendered: %+v", doc.Components)
	}
	for _, c := range section.Children {
		if c.Caption != "1" {
			t.Fatalf("unexpected count: %+v", c)
		}
	}
	if !strings.Contains(section.Children[1].Detail, "Excel (XLSX) · 1") {
		t.Fatalf("document formats: %q", section.Children[1].Detail)
	}

	doc = &Document{deskLive: true, guest: true}
	must(s.workList(doc, "summary", "", p.ID, []store.PersonalProject{p}))
	for _, c := range doc.Components {
		if c.Title == "Материалы проекта" {
			t.Fatal("guest received project counts")
		}
	}
}
