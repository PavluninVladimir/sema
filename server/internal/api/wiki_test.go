package api

import (
	"strings"
	"testing"
)

func TestWikiLifecycle(t *testing.T) {
	s, _ := testServer(t)
	doc, e := s.buildScreenForPhone(wikiScreen+":new", "", "", 0, false, false, deskLayout)
	if e != nil || len(doc.Components) < 2 {
		t.Fatal(e)
	}
	save := doc.Components[1].Submit
	req := actionRequest{Action: save.Action, Target: save.Target, Params: map[string]string{"title": "Инструкция", "body": "Регламент"}}
	if _, e = s.execute(req); e == nil {
		t.Fatal("web save")
	}
	req.desk = true
	screen, e := s.execute(req)
	if e != nil || !strings.HasPrefix(screen, wikiScreen+":view:") {
		t.Fatal(e, screen)
	}
	doc, e = s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
	if e != nil || doc.Heading != "Инструкция" || doc.Storable || doc.Components[1].Text != "Регламент" {
		t.Fatal(e)
	}
	if _, e = s.buildScreenForPhone(screen, "", "", 0, false, true, deskLayout); e == nil {
		t.Fatal("snapshot")
	}
	if _, e = s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout, func(o *screenOptions) { o.guest = true }); e == nil {
		t.Fatal("guest")
	}
	if _, err := s.buildScreen(screen, "", "", 0); err == nil {
		t.Fatal("wiki in ordinary JSON")
	}
	if webDoc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, func(o *screenOptions) { o.pwa = true }); err != nil || webDoc.Storable || webDoc.Heading != "Инструкция" {
		t.Fatal("web", err)
	}
}
func TestWikiMemory(t *testing.T) {
	s, _ := testServer(t)
	for _, screen := range []string{wikiScreen, personalScreen, "memory", "memory:log", "memory:sessions", "memory:graph"} {
		doc, e := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if e != nil {
			t.Fatal(screen, e)
		}
		if doc.Active != wikiScreen || doc.PanelTitle != "Вики" || len(doc.Panel) < 2 || doc.Panel[1].ID != "memory" {
			t.Fatal(screen, doc.Active, doc.Panel)
		}
		for _, sc := range doc.Screens {
			if sc.ID == "memory" {
				t.Fatal("duplicate top-level entry")
			}
		}
		if deskMemoryScreen(screen) && (doc.ActivePanel != "memory" || len(doc.Subtabs) != 4) {
			t.Fatal(screen, doc.Subtabs)
		}
	}
	ordinary, e := s.buildScreen("memory", "", "", 0)
	if e != nil || ordinary.Active != "memory" {
		t.Fatal("web memory changed", e)
	}
}
