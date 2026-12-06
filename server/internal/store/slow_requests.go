package store

import "time"

const (
	slowRequestRetention = 7 * 24 * time.Hour
	slowRequestMaxRows   = 512
)

type SlowRequest struct {
	At                                                                      time.Time
	Source, Section, Method                                                 string
	TotalMS, ServerMS, SQLMS, SQLMaxMS, ActionMS, MenuMS, BuildMS, RenderMS int64
}

func (s *Store) migrateSlowRequests() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS slow_http_requests (
		id INTEGER PRIMARY KEY,
		at TEXT NOT NULL,
		source TEXT NOT NULL,
		section TEXT NOT NULL,
		method TEXT NOT NULL,
		total_ms INTEGER NOT NULL,
		server_ms INTEGER NOT NULL,
		sql_ms INTEGER NOT NULL,
		sql_max_ms INTEGER NOT NULL,
		action_ms INTEGER NOT NULL,
		menu_ms INTEGER NOT NULL,
		build_ms INTEGER NOT NULL,
		render_ms INTEGER NOT NULL
	)`)
	return err
}

func (s *Store) AddSlowRequests(batch []SlowRequest) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range batch {
		if _, err := tx.Exec(`INSERT INTO slow_http_requests
		(at, source, section, method, total_ms, server_ms, sql_ms, sql_max_ms, action_ms, menu_ms, build_ms, render_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.At.UTC().Format(time.RFC3339), r.Source, r.Section, r.Method,
			r.TotalMS, r.ServerMS, r.SQLMS, r.SQLMaxMS, r.ActionMS, r.MenuMS, r.BuildMS, r.RenderMS); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM slow_http_requests WHERE at < ? OR id <= COALESCE(
		(SELECT id FROM slow_http_requests ORDER BY id DESC LIMIT 1 OFFSET ?), 0)`,
		slowRequestCutoff(), slowRequestMaxRows); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecentSlowRequests(limit int) ([]SlowRequest, error) {
	rows, err := s.db.Query(`SELECT at, source, section, method, total_ms, server_ms, sql_ms, sql_max_ms,
		action_ms, menu_ms, build_ms, render_ms FROM slow_http_requests WHERE at >= ? ORDER BY at DESC, id DESC LIMIT ?`,
		slowRequestCutoff(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SlowRequest
	for rows.Next() {
		var r SlowRequest
		var at string
		if err := rows.Scan(&at, &r.Source, &r.Section, &r.Method, &r.TotalMS, &r.ServerMS, &r.SQLMS, &r.SQLMaxMS,
			&r.ActionMS, &r.MenuMS, &r.BuildMS, &r.RenderMS); err != nil {
			return nil, err
		}
		r.At, err = time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) PruneSlowRequests() error {
	_, err := s.db.Exec(`DELETE FROM slow_http_requests WHERE at < ?`, slowRequestCutoff())
	return err
}

func slowRequestCutoff() string {
	return time.Now().UTC().Add(-slowRequestRetention).Format(time.RFC3339)
}
