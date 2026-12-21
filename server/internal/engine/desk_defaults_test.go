package engine

import (
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
)

func TestDeskDefaultsPreserveEdits(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	e.loadBuiltinSkills()
	list := e.Skills()
	if len(list) < 3 {
		t.Fatal("missing fixtures")
	}
	list[0].EditedBy = "человек"
	list[1].Text += " Дополнение"
	mine := &store.Skill{Name: "my-notes", Title: "Мои заметки", Text: "Моя инструкция", Source: store.SkillOwn}
	for _, k := range []*store.Skill{mine, list[0], list[1]} {
		if err := st.SaveSkill(k); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := e.removeDeskDefaults(); err != nil {
			t.Fatal(err)
		}
		if len(e.Skills()) != 3 {
			t.Fatalf("got %d skills", len(e.Skills()))
		}
		for _, k := range []*store.Skill{mine, list[0], list[1]} {
			if v, ok := st.Skill(k.Name); !ok || v.Text != k.Text {
				t.Fatal(k.Name)
			}
		}
	}
}
