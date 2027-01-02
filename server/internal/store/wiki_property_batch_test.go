package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestWikiPropertyBatchAtomicAndUndo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wiki.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.CreatePersonalProject("P", "Проект"))
	const original = "---\r\n# поле\r\nСчёт: \"12\" # итоги\r\nСтатус: новое\r\n---\r\nТекст\n~~~bpmn\nсхема\n~~~"
	for _, p := range []WikiPage{
		{ID: "A", Title: "Главная", Project: "P", Body: original},
		{ID: "B", Title: "Статья", Project: "P", Parent: "A", Favorite: true, Body: "---\nСчёт: '34'\n---\nВложенная"},
		{ID: "C", Title: "Другая", Body: original},
	} {
		check(s.SaveWikiPage(p))
	}
	req := WikiTypeRequest{Project: "P", Key: "Счёт", Kind: "number", Action: "preview"}
	plan, err := s.WikiPropertyBatch(req)
	check(err)
	if plan.Changed != 2 || plan.Blocked != 0 || len(plan.Rows) != 2 {
		t.Fatalf("%+v", plan)
	}
	req.Action = "apply"
	req.Token = plan.Token
	if _, e := s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeInvalid) {
		t.Fatal(e)
	}
	req.Confirm = true
	applied, err := s.WikiPropertyBatch(req)
	check(err)
	if applied.Undo == "" {
		t.Fatal("missing undo")
	}
	a, e := s.WikiPage("A")
	check(e)
	b, e := s.WikiPage("B")
	check(e)
	c, e := s.WikiPage("C")
	check(e)
	if a.Version != 2 || a.Body != strings.Replace(original, "\"12\"", "12", 1) || b.Parent != "A" || !b.Favorite || b.Version != 2 || c.Body != original || c.Version != 1 {
		t.Fatal(a, b, c)
	}
	if _, e = s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeStale) {
		t.Fatal(e)
	}
	s.Close()
	s, err = Open(path)
	check(err)
	req.Action = "preview"
	req.Kind = "checkbox"
	again, err := s.WikiPropertyBatch(req)
	check(err)
	if again.Undo != applied.Undo {
		t.Fatal("missing undo after reopen")
	}
	req.Action = "undo"
	req.Token = again.Undo
	result, e := s.WikiPropertyBatch(req)
	check(e)
	a, e = s.WikiPage("A")
	check(e)
	if a.Body != original || a.Version != 3 || result.Changed != 2 {
		t.Fatal(a, result)
	}
	if _, e = s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeStale) {
		t.Fatal(e)
	}
}

func TestWikiPropertyBatchBlockedOrStale(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "wiki.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := WikiPage{ID: "A", Title: "Один", Body: "---\nx: '12'\n---\n"}
	b := WikiPage{ID: "B", Title: "Два", Body: "---\nx: нет\n---\n"}
	req := WikiTypeRequest{Key: "x", Kind: "number", Action: "preview"}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.SaveWikiPage(a))
	plan, e := s.WikiPropertyBatch(req)
	check(e)
	check(s.SaveWikiPage(b))
	req.Action = "apply"
	req.Token = plan.Token
	req.Confirm = true
	if _, e = s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeStale) {
		t.Fatal(e)
	}
	req.Action = "preview"
	plan, e = s.WikiPropertyBatch(req)
	check(e)
	if plan.Blocked != 1 {
		t.Fatal(plan)
	}
	req.Action = "apply"
	req.Token = plan.Token
	if _, e = s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeInvalid) {
		t.Fatal(e)
	}
	b.Version = 1
	b.Body = a.Body
	check(s.SaveWikiPage(b))
	req.Action = "preview"
	plan, e = s.WikiPropertyBatch(req)
	check(e)
	req.Action = "apply"
	req.Token = plan.Token
	applied, e := s.WikiPropertyBatch(req)
	check(e)
	b, e = s.WikiPage("B")
	check(e)
	b.Body += "новый текст"
	check(s.SaveWikiPage(b))
	req.Action = "undo"
	req.Token = applied.Undo
	if _, e = s.WikiPropertyBatch(req); !errors.Is(e, ErrWikiTypeStale) {
		t.Fatal(e)
	}
	a, e = s.WikiPage("A")
	check(e)
	if a.Version != 2 {
		t.Fatal(a)
	}
}

func TestWikiPropertyBatchConversions(t *testing.T) {
	for _, tc := range []struct{ source, kind, want string }{
		{"'12.25'", "number", "12.25"},
		{"12", "list", `["12"]`},
		{"'да'", "checkbox", "true"},
		{"2026-12-30", "text", `"30.12.2026"`},
		{"31.12.2026", "date", `"2026-12-31"`},
		{"2026-12-30", "datetime-local", `"2026-12-30T00:00:00"`},
		{"[тест]", "text", `"тест"`},
		{"[первый, второй]", "text", ""},
		{"{вложенное: поле}", "text", ""},
		{"2026-12-30T12:15:00", "date", ""},
		{"'9007199254740993'", "number", ""},
	} {
		body := "---\nПоле: " + tc.source + "\nДругое: да\n---\nТекст"
		var row WikiTypeRow
		next, found := wikiBatchConvert(body, "Поле", tc.kind, &row)
		if !found || (row.Problem != "") != (tc.want == "") || tc.want != "" && next != strings.Replace(body, tc.source, tc.want, 1) {
			t.Errorf("%+v => %q %+v", tc, next, row)
		}
	}
}

func TestWikiPropertyBatchRollsBackOnWriteFailure(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "wiki.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const original = "---\nx: '12'\n---\n"
	for _, id := range []string{"A", "B"} {
		if e := s.SaveWikiPage(WikiPage{ID: id, Title: id, Body: original}); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.db.Exec("CREATE TRIGGER reject_second BEFORE UPDATE ON wiki_pages WHEN old.id='B' BEGIN SELECT RAISE(ABORT,'test'); END;"); e != nil {
		t.Fatal(e)
	}
	r := WikiTypeRequest{Action: "preview", Key: "x", Kind: "number"}
	plan, e := s.WikiPropertyBatch(r)
	if e != nil {
		t.Fatal(e)
	}
	r.Action, r.Confirm, r.Token = "apply", true, plan.Token
	if _, e = s.WikiPropertyBatch(r); e == nil {
		t.Fatal("failed write committed")
	}
	page, e := s.WikiPage("A")
	if e != nil || page.Body != original || page.Version != 1 {
		t.Fatal(page, e)
	}
	var count int
	if e = s.db.QueryRow("SELECT COUNT(*) FROM wiki_history WHERE page='A'").Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
}
