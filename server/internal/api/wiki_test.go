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

func TestWikiEditorTree(t *testing.T) {
	s, _ := testServer(t)
	get := func(screen string) *Document {
		d, e := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if e != nil || d.Wiki == nil {
			t.Fatal(screen, e)
		}
		return d
	}
	create := func(title, body string) string {
		d := get(wikiScreen + ":new")
		target := d.Components[1].Submit.Target
		req := actionRequest{desk: true, Action: "desk_wiki_save", Screen: d.Screen, Target: target, Params: map[string]string{"title": title, "body": body}}
		addr, err := s.execute(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.execute(req); err != nil {
			t.Fatal("повтор", err)
		}
		return addr
	}
	addr := create("Решение", "Текст")
	other := create("Встреча", "[[Решение]] и [[Решение]]")
	d := get(addr)
	if len(d.Wiki.Pages) != 2 || len(d.Wiki.Backlinks) != 1 || d.Wiki.Backlinks[0] != get(other).Wiki.Current.ID {
		t.Fatal(d.Wiki)
	}
	for _, p := range d.Wiki.Pages {
		if p.Body != "" {
			t.Fatal("чужой текст в дереве")
		}
	}
	req := actionRequest{desk: true, Action: "desk_wiki_save", Screen: wikiScreen + ":edit:" + d.Wiki.Current.ID, Target: d.Wiki.Current.ID + "~1", Params: map[string]string{"title": "Решение", "body": "Версия два", "parent": "", "favorite": "true"}}
	if _, err := s.execute(req); err != nil {
		t.Fatal(err)
	}
	req.Params["body"] = "Устаревший текст"
	if _, err := s.execute(req); err == nil {
		t.Fatal("не обнаружен конфликт")
	}
	if saved := get(addr).Wiki.Current; saved.Body != "Версия два" || saved.Version != 2 || !saved.Favorite {
		t.Fatal(saved)
	}
	create("Решение", "Другое")
	if len(get(addr).Wiki.Backlinks) != 0 {
		t.Fatal("неоднозначная ссылка")
	}
	web, err := s.buildScreenForPhone(addr, "", "", 0, false, false, func(o *screenOptions) { o.pwa = true })
	if err != nil || web.Wiki == nil || len(web.Wiki.Pages) != 3 {
		t.Fatal(err)
	}
}
