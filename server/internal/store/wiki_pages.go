package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

type WikiPage struct {
	PropertyTypes                    map[string]string `json:",omitempty"`
	ID, Project, Title, Body, Parent string
	Favorite                         bool
	Properties                       map[string][]string `json:",omitempty"`
	Created, Version, Updated        int64
}

var ErrWikiConflict = errors.New("Страница изменилась. Скопируйте свои правки и откройте её заново.")

func (s *Store) WikiPage(id string) (WikiPage, error) {
	var p WikiPage
	err := s.db.QueryRow("SELECT id,project,title,body,version,updated,parent,favorite,"+wikiCreated+" FROM wiki_pages WHERE id=?", id).Scan(&p.ID, &p.Project, &p.Title, &p.Body, &p.Version, &p.Updated, &p.Parent, &p.Favorite, &p.Created)
	p.Properties = wikiIndex(p.Body)
	return p, err
}

func (s *Store) WikiPages(project, query string) ([]WikiPage, error) {
	rows, err := s.db.Query("SELECT id,project,title,body,version,updated,parent,favorite FROM wiki_pages WHERE (?='' OR project=?) ORDER BY updated DESC,rowid DESC", project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	labelQuery := wikiDiagramLabelQuery(query)
	var pages []WikiPage
	for rows.Next() {
		var p WikiPage
		if err := rows.Scan(&p.ID, &p.Project, &p.Title, &p.Body, &p.Version, &p.Updated, &p.Parent, &p.Favorite); err != nil {
			return nil, err
		}
		pageMatches := query == "" || strings.Contains(strings.ToLower(p.Title), query) || strings.Contains(strings.ToLower(p.Body), query)
		if !pageMatches && !labelQuery {
			continue
		}
		// Не передаём весь документ в список.
		p.Body = wikiSummary(p.Body)
		if !pageMatches && !wikiLabelMatches(p.Body, query) {
			continue
		}
		if utf8.RuneCountInString(p.Body) > 120 {
			p.Body = string([]rune(p.Body)[:120]) + "…"
		}
		pages = append(pages, p)
	}
	return pages, rows.Err()
}

func (s *Store) SaveWikiPage(p WikiPage) error {
	return s.SaveWikiLinked(p, "")
}
func (s *Store) SaveWikiLinked(p WikiPage, task string) error {
	return s.workTx(func(tx *sql.Tx) error {
		if e := writePage(tx, p); e != nil {
			return e
		}
		if task != "" {
			return linkWork(tx, task, p.ID, true)
		}
		return nil
	})
}
func writePage(tx *sql.Tx, p WikiPage) error {
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" || utf8.RuneCountInString(p.Title) > 180 {
		return errors.New("Укажите название страницы до 180 символов.")
	}
	if p.ID == "" || p.Version < 0 {
		return ErrWikiConflict
	}
	if p.Project != "" {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM personal_projects WHERE id=?", p.Project).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return errors.New("Выберите существующий проект или общую базу.")
		}
	}
	if err := checkWikiKinds(tx, p); err != nil {
		return err
	}
	p.Updated = time.Now().Unix()
	if p.Version == 0 {
		res, err := tx.Exec("INSERT INTO wiki_pages(id,project,title,body,updated,parent,favorite) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", p.ID, p.Project, p.Title, p.Body, p.Updated, p.Parent, p.Favorite)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 1 {
			return err
		}
		var old WikiPage
		err = tx.QueryRow("SELECT version,title,body,project,parent,favorite FROM wiki_pages WHERE id=?", p.ID).Scan(&old.Version, &old.Title, &old.Body, &old.Project, &old.Parent, &old.Favorite)
		if err == nil && old.Version == 1 && old.Title == p.Title && old.Body == p.Body && old.Project == p.Project && old.Parent == p.Parent && old.Favorite == p.Favorite {
			return nil
		}
		return ErrWikiConflict
	}
	var identical bool
	if err := tx.QueryRow("SELECT project=? AND title=? AND body=? AND parent=? AND favorite=? FROM wiki_pages WHERE id=? AND version=?", p.Project, p.Title, p.Body, p.Parent, p.Favorite, p.ID, p.Version).Scan(&identical); err != nil {
		if err == sql.ErrNoRows {
			return ErrWikiConflict
		}
		return err
	}
	if identical {
		return nil
	}
	res, err := tx.Exec("UPDATE wiki_pages SET project=?,title=?,body=?,updated=?,parent=?,favorite=?,version=version+1 WHERE id=? AND version=?", p.Project, p.Title, p.Body, p.Updated, p.Parent, p.Favorite, p.ID, p.Version)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	return ErrWikiConflict
}
