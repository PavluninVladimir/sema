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

func TestWikiDocumentProperties(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "properties.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	body := "---\ncreated: 2000-01-01\ntags: [проект, встречи/план]\nготово: false\nоценка: 0\n---\n- [ ] Сверить сроки"
	p := WikiPage{ID: "test", Title: "Документ", Body: body}
	if err = s.SaveWikiPage(p); err != nil {
		t.Fatal(err)
	}
	p, err = s.WikiPage(p.ID)
	if err != nil || p.Created == 0 || p.Created != p.Updated || p.Properties["оценка"][0] != "0" || p.Properties["готово"][0] != "false" || WikiContent(p.Body) != "- [ ] Сверить сроки" {
		t.Fatal(p, err)
	}
	if err = s.SaveWikiPage(p); err != nil {
		t.Fatal(err)
	}
	p.Body = strings.Replace(body, "false", "true", 1)
	if err = s.SaveWikiPage(p); err != nil {
		t.Fatal(err)
	}
	q, err := s.WikiPage(p.ID)
	if err != nil || p.Created != q.Created || q.Version != 2 || q.Body != p.Body {
		t.Fatal(q, err)
	}
	for _, bad := range []string{"x: 1\nx: 2", "x: [", "__proto__: 1", "x: &x [*x]"} {
		q.Body = "---\n" + bad + "\n---\n"
		if s.SaveWikiPage(q) == nil {
			t.Fatal(bad)
		}
	}
	tree, _, err := s.WikiTree(q)
	if err != nil || len(tree) != 1 || tree[0].Body != "" || tree[0].Properties["готово"][0] != "true" {
		t.Fatal(tree, err)
	}
	if _, err = s.db.Exec("DELETE FROM wiki_history WHERE page='test' AND version=1"); err != nil {
		t.Fatal(err)
	}
	old, err := s.WikiPage("test")
	if err != nil || old.Created != 0 {
		t.Fatal(old, err)
	}
}

func TestWikiAliasBacklinks(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "links.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := WikiPage{ID: "a", Title: "Отчёт", Body: "---\naliases: [Итоги]\n---\n## Январь"}
	for _, p := range []WikiPage{a, {ID: "b", Title: "План", Body: "[[Итоги#Январь|Результаты]]"}, {ID: "c", Title: "Код", Body: "`[[Отчёт]]`\n~~~\n[[Итоги]]\n~~~"}} {
		if err := s.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	a.Version = 1
	_, refs, err := s.WikiTree(a)
	if err != nil || len(refs) != 1 || refs[0] != "b" {
		t.Fatal(refs, err)
	}
	if err = s.SaveWikiPage(WikiPage{ID: "d", Title: "Итоги"}); err != nil {
		t.Fatal(err)
	}
	_, refs, err = s.WikiTree(a)
	if err != nil || len(refs) != 0 {
		t.Fatal(refs, err)
	}
}

func TestWikiPropertyKinds(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "kinds.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := WikiPage{ID: "first", Title: "Первая", Body: "---\nдата: 2026-01-01\nвес: 0\n---\n"}
	b := WikiPage{ID: "next", Title: "Следующая", Body: "---\nдата: \"2026-01-02\"\nвес: 3\n---\n"}
	for _, p := range []WikiPage{a, b} {
		if err = s.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	b.Version = 1
	for _, bad := range []string{"дата: вчера", "вес: true", "вес: [1,2]", "дата: 2026-02-01T10:20:00"} {
		b.Body = "---\n" + bad + "\n---\n"
		if err = s.SaveWikiPage(b); err == nil || !strings.Contains(err.Error(), "Первая") {
			t.Fatal(bad, err)
		}
	}
	if v, e := s.WikiPage(b.ID); e != nil || v.Version != 1 {
		t.Fatal(v, e)
	}
	if err = s.CreatePersonalProject("TEST", "Отдельная база"); err != nil {
		t.Fatal(err)
	}
	b.Project = "TEST"
	if err = s.SaveWikiPage(b); err != nil {
		t.Fatal(err)
	}
}

func TestWikiInlineTagIndex(t *testing.T) {
	body := "---\ntags: [Встреча, проект/а]\n---\n# Заголовок #встреча #Проект/А (#дела)\n`#код` [[Заметка#раздел]] https://x/#url\n~~~\n#код\n~~~\n#итог"
	if got := strings.Join(wikiIndex(body)["tags"], ","); got != "Встреча,проект/а,дела,итог" {
		t.Fatal(got)
	}
}
