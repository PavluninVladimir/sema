package store

import (
	"crypto/rand"
	"database/sql"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	ext "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"strings"
)

type WorkDraft struct{ Title, Assignee, Due string }

// Дерево Markdown отличает элементы списка от образцов в блоках кода.
func openItems(body string) []string {
	raw := []byte(body)
	tree := goldmark.New(goldmark.WithExtensions(extension.TaskList)).Parser().Parse(text.NewReader(raw))
	var out []string
	seen := map[string]bool{}
	ast.Walk(tree, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		box, ok := n.(*ext.TaskCheckBox)
		if !ok || !in || box.IsChecked {
			return ast.WalkContinue, nil
		}
		var b strings.Builder
		for next := box.NextSibling(); next != nil; next = next.NextSibling() {
			b.Write(next.Text(raw))
		}
		title := strings.Join(strings.Fields(b.String()), " ")
		if title != "" && !seen[title] {
			out = append(out, title)
			seen[title] = true
		}
		return ast.WalkContinue, nil
	})
	return out
}
func (s *Store) Drafts(id string, version int64) ([]WorkDraft, error) {
	p, e := s.WikiPage(id)
	if e != nil || p.Version != version {
		return nil, ErrWikiConflict
	}
	rows, e := s.db.Query("SELECT item FROM work_sources WHERE page=?", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var title string
		if e = rows.Scan(&title); e != nil {
			return nil, e
		}
		used[title] = true
	}
	var out []WorkDraft
	for _, title := range openItems(p.Body) {
		if !used[title] {
			out = append(out, WorkDraft{Title: title})
		}
	}
	return out, rows.Err()
}
func (s *Store) ApplyDrafts(page string, version int64, items []WorkDraft) error {
	return s.workTx(func(tx *sql.Tx) error {
		var body, project string
		if e := tx.QueryRow("SELECT body,project FROM wiki_pages WHERE id=? AND version=?", page, version).Scan(&body, &project); e != nil {
			return ErrWikiConflict
		}
		valid := map[string]bool{}
		for _, v := range openItems(body) {
			valid[v] = true
		}
		for _, d := range items {
			if !valid[d.Title] {
				return ErrWikiConflict
			}
			id := rand.Text()
			r, e := tx.Exec("INSERT OR IGNORE INTO work_sources VALUES(?,?,?)", page, d.Title, id)
			if e != nil {
				return e
			}
			if n, _ := r.RowsAffected(); n == 0 {
				continue
			}
			if e = writeTask(tx, PersonalTask{ID: id, Title: d.Title, Project: project, Assignee: d.Assignee, Due: d.Due}); e != nil {
				return e
			}
			if e = linkWork(tx, id, page, true); e != nil {
				return e
			}
		}
		return nil
	})
}
func (s *Store) MissingChecks(t PersonalTask) ([]string, error) {
	rows, e := s.db.Query("SELECT body FROM wiki_pages JOIN work_links ON page=id WHERE task=? ORDER BY page", t.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	seen := map[string]bool{}
	for _, c := range t.Checks {
		seen[strings.ToLower(strings.Join(strings.Fields(c.Text), " "))] = true
	}
	var out []string
	for rows.Next() {
		var body string
		if e = rows.Scan(&body); e != nil {
			return nil, e
		}
		for _, item := range openItems(body) {
			k := strings.ToLower(item)
			if !seen[k] {
				out = append(out, item)
				seen[k] = true
			}
		}
	}
	return out, rows.Err()
}
