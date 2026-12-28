package api

import (
	"reflect"
	"testing"
)

func TestDeskStableMailAndSeparateTasks(t *testing.T) {
	s, _ := testServer(t)
	var inbox *Screen
	for _, target := range []string{"inbox", "calendar", personalScreen, personalScreen + "~working", personalScreen + "~done", "tasks", "health", "mail-client:drafts"} {
		doc, err := s.buildScreenForPhone(target, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		found := map[string]Screen{}
		for _, sc := range doc.Screens {
			found[sc.ID] = sc
		}
		sc := found["inbox"]
		if sc.Add == nil || sc.Add.Target != "mail-client:new" || !sc.Open || sc.NoSelf || len(sc.Children) < 4 {
			t.Fatalf("%s: missing mail", target)
		}
		if inbox == nil {
			inbox = &sc
		} else if !reflect.DeepEqual(*inbox, sc) {
			t.Fatalf("%s: mail changed", target)
		}
		folders := sc.Children[len(sc.Children)-3:]
		for j, id := range []string{"folders", "drafts", "sent"} {
			if folders[j].ID != mailClientScreen+id {
				t.Fatal(target, folders)
			}
		}
		if found["tasks"].Group != "Сёма сам" || found["tasks"].Title != "Задачи Сёмы" || found[wikiScreen].Title != "Вики" || found[wikiScreen].Group != "" {
			t.Fatal(target, "navigation")
		}
		if isPersonalScreen(target) {
			if doc.Active != wikiScreen || len(doc.Tabs) != 4+len(hubTabs("")) {
				t.Fatal(target, doc.Active, doc.Tabs)
			}
			for _, tab := range doc.Tabs {
				if !isPersonalScreen(tab.ID) {
					t.Fatal(target, tab)
				}
			}
		}
		if target == "tasks" && (doc.Heading != "Задачи Сёмы" || doc.Active != "tasks" || len(doc.Tabs) != 0) {
			t.Fatal(doc.Heading, doc.Active, doc.Tabs)
		}
	}
	ordinary, err := s.buildScreen("tasks", "", "", 0)
	if err != nil || ordinary.Heading != "Задачи" {
		t.Fatal("web changed", err)
	}
	for _, sc := range ordinary.Screens {
		if isPersonalScreen(sc.ID) || (sc.ID == "inbox" && sc.Add != nil) {
			t.Fatal("desk menu in web")
		}
	}
	mail, err := s.buildScreen("inbox", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range mail.ToolbarMenu {
		if a.Target == wikiScreen {
			return
		}
	}
	t.Fatal("Нет вики в меню действий почты")
}

func TestDeskMenuWithoutAccounts(t *testing.T) {
	m := deskMenu([]Screen{{ID: "inbox"}, {ID: "calendar"}})
	if len(m) != 2 || m[0].Add != nil || len(m[0].Children) != 0 {
		t.Fatal("invented account or scheduler")
	}
}
