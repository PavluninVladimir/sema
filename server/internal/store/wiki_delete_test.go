package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestDeleteWikiPageKeepsDescendants(t *testing.T) {
	s := testStore(t)
	for _, p := range []WikiPage{
		{ID: "root", Title: "Корень"},
		{ID: "parent", Title: "Удаляемая", Parent: "root"},
		{ID: "child", Title: "Дочерняя", Parent: "parent"},
		{ID: "grandchild", Title: "Вложенная", Parent: "child"},
	} {
		if err := s.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.WikiLink("child", "parent", true); err != nil {
		t.Fatal(err)
	}
	if err := s.WikiLink("parent", "root", true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWikiPage("parent", 1, "other-project"); !errors.Is(err, ErrWikiConflict) {
		t.Fatal(err)
	}
	if err := s.DeleteWikiPage("parent", 1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WikiPage("parent"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	for id, parent := range map[string]string{"root": "", "child": "root", "grandchild": "child"} {
		p, err := s.WikiPage(id)
		if err != nil || p.Parent != parent {
			t.Fatalf("стр. %q: родитель %q, ошибка %v", id, p.Parent, err)
		}
	}
	var links, versions int
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM wiki_edges), (SELECT count(*) FROM wiki_history WHERE page='parent')").Scan(&links, &versions); err != nil || links != 0 || versions != 0 {
		t.Fatal(links, versions, err)
	}
}
