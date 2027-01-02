package api

import (
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
)

func TestWikiHistoryRestoresAsNewVersion(t *testing.T) {
	s, _ := testServer(t)
	st := s.eng.Store()
	for i, body := range []string{"# Начало", "Новый текст"} {
		if err := st.SaveWikiPage(store.WikiPage{ID: "Article", Version: int64(i), Title: "План", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	route := hub + "versions:Article"
	d, err := s.buildScreenForPhone(route, "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Components) != 3 || len(d.Components[1].Actions) != 0 || len(d.Components[2].Actions) != 1 || d.Components[2].Children[0].Style != "wiki-body" {
		t.Fatal("неверный список версий")
	}
	a := d.Components[2].Actions[0]
	if a.Confirm == "" {
		t.Fatal("нет подтверждения")
	}
	r := actionRequest{desk: true, Screen: route, Action: a.Action, Target: a.Target}
	if _, err = s.execute(r); err != nil {
		t.Fatal(err)
	}
	list, err := st.WorkHistory("Article", true)
	if err != nil || len(list) != 3 || list[0].Body != "# Начало" || list[1].Body != "Новый текст" {
		t.Fatal("история потеряна", err)
	}
	if _, err = s.execute(r); err == nil {
		t.Fatal("повтор устаревшего восстановления")
	}
}
