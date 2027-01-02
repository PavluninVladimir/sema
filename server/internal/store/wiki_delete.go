package store

import "database/sql"

func (s *Store) DeleteWikiPage(id string, version int64, project string) error {
	return s.workTx(func(tx *sql.Tx) error {
		var parent string
		err := tx.QueryRow("SELECT parent FROM wiki_pages WHERE id=? AND version=? AND (?='' OR project=?)", id, version, project, project).Scan(&parent)
		if err == sql.ErrNoRows {
			return ErrWikiConflict
		}
		if err != nil {
			return err
		}
		// Поднимаем только прямых потомков. У каждого появляется новая версия.
		if _, err := tx.Exec("UPDATE wiki_pages SET parent=?,version=version+1,updated=unixepoch() WHERE parent=?", parent, id); err != nil {
			return err
		}
		for _, query := range []string{
			"DELETE FROM work_links WHERE page=?1",
			"DELETE FROM work_imports WHERE page=?1",
			"DELETE FROM work_sources WHERE page=?1",
			"DELETE FROM wiki_edges WHERE src=?1 OR dst=?1",
			"DELETE FROM wiki_history WHERE page=?1",
			"DELETE FROM wiki_pages WHERE id=?1",
		} {
			if _, err := tx.Exec(query, id); err != nil {
				return err
			}
		}
		return nil
	})
}
