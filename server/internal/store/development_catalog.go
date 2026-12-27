package store

import (
	"database/sql"
	"errors"
)

func (s *Store) DevelopmentCatalog() (string, int64, error) {
	if _, e := s.db.Exec("CREATE TABLE IF NOT EXISTS development_catalog(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL, version INTEGER NOT NULL)"); e != nil {
		return "", 0, e
	}
	var body string
	var v int64
	e := s.db.QueryRow("SELECT body,version FROM development_catalog WHERE id=1").Scan(&body, &v)
	if errors.Is(e, sql.ErrNoRows) {
		return "", 0, nil
	}
	return body, v, e
}
func (s *Store) SaveDevelopmentCatalog(body string, v int64) error {
	if _, _, e := s.DevelopmentCatalog(); e != nil {
		return e
	}
	var r sql.Result
	var e error
	if v == 0 {
		r, e = s.db.Exec("INSERT OR IGNORE INTO development_catalog(id,body,version) VALUES(1,?,1)", body)
	} else {
		r, e = s.db.Exec("UPDATE development_catalog SET body=?,version=version+1 WHERE id=1 AND version=?", body, v)
	}
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return errors.New("каталог изменился, откройте его заново")
	}
	return nil
}
