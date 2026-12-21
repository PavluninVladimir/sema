package api

import (
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strconv"
	"strings"
	"testing"
)

func TestDeskGuardrails(t *testing.T) {
	s, st := testServer(t)
	if items, e := st.MemoryAreas(); e != nil || len(items) != 0 {
		t.Fatal("предустановленные группы", items, e)
	}
	if err := s.eng.CreateArea("маршруты", "Маршруты"); err != nil {
		t.Fatal(err)
	}
	c, e := st.MemoryConsumer(store.ConsumerMCP, "Автотест", "/tmp/demo")
	if e != nil {
		t.Fatal(e)
	}
	open := func(screen string) *Document {
		doc, e := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if e != nil || doc.ActivePanel != "memory" || len(doc.Filters) > 0 {
			t.Fatal(screen, e)
		}
		for _, tab := range doc.Subtabs {
			if strings.Contains(tab.Title, "Област") {
				t.Fatal(tab)
			}
		}
		for _, v := range doc.Components {
			if v.ID == "newarea" || v.Type == "matrix" || strings.Contains(v.Title, "Области") {
				t.Fatal(screen, v.Title)
			}
		}
		return doc
	}
	open("memory")
	for _, screen := range []string{"memory~areas", "memory~guardrails"} {
		doc := open(screen)
		if doc.ActiveSubtab != "memory~guardrails" || doc.Components[0].Title != "Правила памяти" {
			t.Fatal(screen)
		}
	}
	screen := "memory~connection:" + strconv.FormatInt(c.ID, 10)
	for _, grant := range []bool{true, false} {
		doc := open(screen)
		a := doc.Components[1].Children[0].Actions[0]
		if grant && a.Confirm == "" {
			t.Fatal("нет подтверждения")
		}
		if _, e = s.execute(actionRequest{Action: a.Action, Target: a.Target, desk: true}); e != nil {
			t.Fatal(e)
		}
		after, err := st.MemoryConsumerByID(c.ID)
		if err != nil || after.Has("маршруты") != grant {
			t.Fatal(after, err)
		}
	}
}
