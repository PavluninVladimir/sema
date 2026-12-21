package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestWikiPersistenceAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wiki.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.Close() }()
	if e = s.CreatePersonalProject("TEST", "Моя команда"); e != nil {
		t.Fatal(e)
	}
	p := WikiPage{ID: "first", Project: "TEST", Title: " План ", Body: "Документы\n" + strings.Repeat("Кириллица ", 30)}
	for _, item := range []WikiPage{p, p, {ID: "other", Title: "Общая страница"}} {
		if e = s.SaveWikiPage(item); e != nil {
			t.Fatal(e)
		}
	}
	if pages, e := s.WikiPages("", ""); e != nil || len(pages) != 2 {
		t.Fatal(e, pages)
	}
	if pages, e := s.WikiPages("TEST", "киРИЛ"); e != nil || len(pages) != 1 || pages[0].Title != "План" || len([]rune(pages[0].Body)) != 121 {
		t.Fatal(e, pages)
	}
	if pages, e := s.WikiPages("TEST", "общая"); e != nil || len(pages) != 0 {
		t.Fatal(e, pages)
	}
	if e = s.SaveWikiPage(WikiPage{ID: "x", Title: " ", Body: "!"}); e == nil {
		t.Fatal("empty title")
	}
	if e = s.SaveWikiPage(WikiPage{ID: "x", Title: "Да", Project: "OTHER"}); e == nil {
		t.Fatal("unknown project")
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	old, e := s.WikiPage(p.ID)
	if e != nil || old.Body != p.Body || old.Version != 1 {
		t.Fatal(old, e)
	}
	changed := old
	changed.Body = "Обновлено"
	if e = s.SaveWikiPage(changed); e != nil {
		t.Fatal(e)
	}
	if e = s.SaveWikiPage(old); !errors.Is(e, ErrWikiConflict) {
		t.Fatal(e)
	}
	got, e := s.WikiPage(p.ID)
	if e != nil || got.Version != 2 || got.Body != changed.Body {
		t.Fatal(got, e)
	}
}
