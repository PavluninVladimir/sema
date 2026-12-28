package store

import "database/sql"

func linkWork(tx *sql.Tx, task, page string, add bool) error {
	q := "DELETE FROM work_links WHERE task=? AND page=?"
	if add {
		q = "INSERT OR IGNORE INTO work_links(task,page) VALUES(?,?)"
	}
	_, e := tx.Exec(q, task, page)
	return e
}
func (s *Store) LinkWork(task, page string, add bool) error {
	return s.workTx(func(tx *sql.Tx) error { return linkWork(tx, task, page, add) })
}

type WorkLink struct{ Task, Page string }

func (s *Store) WorkLinks() ([]WorkLink, error) {
	rows, e := s.db.Query("SELECT task,page FROM work_links ORDER BY task,page")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var links []WorkLink
	for rows.Next() {
		var l WorkLink
		if e = rows.Scan(&l.Task, &l.Page); e != nil {
			return nil, e
		}
		links = append(links, l)
	}
	return links, rows.Err()
}
func (s *Store) WikiLink(from, to string, add bool) error {
	if !add {
		_, e := s.db.Exec("DELETE FROM wiki_edges WHERE src=? AND dst=?", from, to)
		return e
	}
	r, e := s.db.Exec("INSERT OR IGNORE INTO wiki_edges SELECT a.id,b.id FROM wiki_pages a JOIN wiki_pages b ON a.project=b.project WHERE a.id=? AND b.id=? AND a.id<>b.id", from, to)
	if e != nil {
		return e
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrWikiConflict
	}
	return nil
}
func (s *Store) WikiNeighbors(id string) ([]WorkLink, error) {
	rows, e := s.db.Query("SELECT src,dst FROM wiki_edges WHERE ? IN(src,dst)", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var links []WorkLink
	for rows.Next() {
		var l WorkLink
		if e = rows.Scan(&l.Task, &l.Page); e != nil {
			return nil, e
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

type WorkRevision struct {
	Version, Stamp      int64
	Author, Title, Body string
}

func (s *Store) WorkHistory(id string, wiki bool) ([]WorkRevision, error) {
	q := "SELECT version,stamp,author,'',snapshot FROM task_history WHERE task=? ORDER BY version DESC"
	if wiki {
		q = "SELECT version,stamp,author,title,body FROM wiki_history WHERE page=? AND project=(SELECT project FROM wiki_pages WHERE id=page) ORDER BY version DESC"
	}
	rows, e := s.db.Query(q, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []WorkRevision
	for rows.Next() {
		var v WorkRevision
		if e = rows.Scan(&v.Version, &v.Stamp, &v.Author, &v.Title, &v.Body); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) RestoreWiki(id string, version, old int64) error {
	p, e := s.WikiPage(id)
	if e != nil || p.Version != version {
		return ErrWikiConflict
	}
	if e = s.db.QueryRow("SELECT title,body FROM wiki_history WHERE page=? AND version=? AND project=?", id, old, p.Project).Scan(&p.Title, &p.Body); e != nil {
		return e
	}
	return s.SaveWikiPage(p)
}

// Источник регистрируется в одной транзакции со страницей.
func (s *Store) ImportMaterial(source string, p WikiPage) (string, error) {
	var id string
	e := s.workTx(func(tx *sql.Tx) error {
		r, e := tx.Exec("INSERT OR IGNORE INTO work_imports(source,page) VALUES(?,?)", source, p.ID)
		if e != nil {
			return e
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return tx.QueryRow("SELECT page FROM work_imports WHERE source=?", source).Scan(&id)
		}
		id = p.ID
		return writePage(tx, p)
	})
	return id, e
}
