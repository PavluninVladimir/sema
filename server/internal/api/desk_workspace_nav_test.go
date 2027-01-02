package api

import (
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskWorkspaceProjectNavigation(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveProject(store.PersonalProject{ID: "WORK", Name: "Пуск", MeetingColor: "blue", Owner: "Я", Phase: "В работе"}); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []string{personalScreen, personalScreen + "~working", personalScreen + "~done", personalScreen + "~new", personalScreen + "~project", wikiScreen, hub + "board", hub + "list", hub + "calendar", hub + "files@WORK", todayScreen} {
		t.Run(screen, func(t *testing.T) {
			doc, err := s.buildScreenForPhone(screen, "", "", 50, false, false, deskLayout)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, p := range doc.Panel {
				if p.Title == "Пуск" && p.Group == "Проекты" && p.Meta == "blue" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("Проект должен быть в меню один раз: %+v", doc.Panel)
			}
		})
	}
}
