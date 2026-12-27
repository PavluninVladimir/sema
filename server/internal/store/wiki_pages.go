package store

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

type WikiPage struct {
	ID, Project, Title, Body string
	Version, Updated         int64
}

var ErrWikiConflict = errors.New("Страница изменилась. Скопируйте свои правки и откройте её заново.")

func (s *Store) WikiPage(id string) (WikiPage, error) {
	var p WikiPage
	err := s.db.QueryRow("SELECT id,project,title,body,version,updated FROM wiki_pages WHERE id=?", id).Scan(&p.ID, &p.Project, &p.Title, &p.Body, &p.Version, &p.Updated)
	return p, err
}

func (s *Store) WikiPages(project, query string) ([]WikiPage, error) {
	rows, err := s.db.Query("SELECT id,project,title,body,version,updated FROM wiki_pages WHERE (?='' OR project=?) ORDER BY updated DESC,rowid DESC", project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	var pages []WikiPage
	for rows.Next() {
		var p WikiPage
		if err := rows.Scan(&p.ID, &p.Project, &p.Title, &p.Body, &p.Version, &p.Updated); err != nil {
			return nil, err
		}
		if query != "" && !strings.Contains(strings.ToLower(p.Title), query) && !strings.Contains(strings.ToLower(p.Body), query) {
			continue
		}
		// Не передаём весь документ в список.
		p.Body = strings.Join(strings.Fields(p.Body), " ")
		if utf8.RuneCountInString(p.Body) > 120 {
			p.Body = string([]rune(p.Body)[:120]) + "…"
		}
		pages = append(pages, p)
	}
	return pages, rows.Err()
}

func (s *Store) SaveWikiPage(p WikiPage) error {
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" || utf8.RuneCountInString(p.Title) > 180 {
		return errors.New("Укажите название страницы до 180 символов.")
	}
	if len(p.Body) > 128<<10 {
		return errors.New("Текст больше 128 КБ. Разделите его на несколько страниц.")
	}
	if p.ID == "" || p.Version < 0 {
		return ErrWikiConflict
	}
	if p.Project != "" {
		var n int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM personal_projects WHERE id=?", p.Project).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return errors.New("Выберите существующий проект или общую базу.")
		}
	}
	p.Updated = time.Now().Unix()
	if p.Version == 0 {
		res, err := s.db.Exec("INSERT INTO wiki_pages(id,project,title,body,updated) VALUES(?,?,?,?,?) ON CONFLICT(id) DO NOTHING", p.ID, p.Project, p.Title, p.Body, p.Updated)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 1 {
			return err
		}
		old, err := s.WikiPage(p.ID)
		if err == nil && old.Version == 1 && old.Title == p.Title && old.Body == p.Body && old.Project == p.Project {
			return nil
		}
		return ErrWikiConflict
	}
	res, err := s.db.Exec("UPDATE wiki_pages SET project=?,title=?,body=?,updated=?,version=version+1 WHERE id=? AND version=?", p.Project, p.Title, p.Body, p.Updated, p.ID, p.Version)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	return ErrWikiConflict
}
