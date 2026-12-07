package store

import (
	"time"
)

const (
	slowRequestRetention = 7 * 24 * time.Hour
	slowRequestMaxRows   = 512
)

type SlowRequest struct {
	ID, CheckMS                                                             int64
	CheckedAt, ClosedAt                                                     string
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
		render_ms INTEGER NOT NULL,
		checked_at TEXT NOT NULL DEFAULT '',
		check_ms INTEGER NOT NULL DEFAULT 0,
		closed_at TEXT NOT NULL DEFAULT ''
	)`)
	if err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"checked_at", `ALTER TABLE slow_http_requests ADD COLUMN checked_at TEXT NOT NULL DEFAULT ''`},
		{"check_ms", `ALTER TABLE slow_http_requests ADD COLUMN check_ms INTEGER NOT NULL DEFAULT 0`},
		{"closed_at", `ALTER TABLE slow_http_requests ADD COLUMN closed_at TEXT NOT NULL DEFAULT ''`},
	} {
		if !s.hasColumn("slow_http_requests", col.name) {
			if _, err := s.db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	return nil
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

const slowRequestFields = `id, at, source, section, method, total_ms, server_ms, sql_ms, sql_max_ms,
	action_ms, menu_ms, build_ms, render_ms, checked_at, check_ms, closed_at`

func scanSlowRequest(row interface{ Scan(...any) error }) (SlowRequest, error) {
	var r SlowRequest
	var at string
	if err := row.Scan(&r.ID, &at, &r.Source, &r.Section, &r.Method, &r.TotalMS, &r.ServerMS, &r.SQLMS, &r.SQLMaxMS,
		&r.ActionMS, &r.MenuMS, &r.BuildMS, &r.RenderMS, &r.CheckedAt, &r.CheckMS, &r.ClosedAt); err != nil {
		return r, err
	}
	var err error
	r.At, err = time.Parse(time.RFC3339, at)
	return r, err
}

func (s *Store) RecentSlowRequests(limit int) ([]SlowRequest, error) {
	rows, err := s.db.Query(`SELECT `+slowRequestFields+` FROM slow_http_requests
		WHERE at >= ? ORDER BY at DESC, id DESC LIMIT ?`, slowRequestCutoff(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SlowRequest
	for rows.Next() {
		r, err := scanSlowRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SlowRequest(id int64, at string) (SlowRequest, error) {
	return scanSlowRequest(s.db.QueryRow(`SELECT `+slowRequestFields+` FROM slow_http_requests
		WHERE id = ? AND at = ? AND at >= ?`, id, at, slowRequestCutoff()))
}

func (s *Store) SaveSlowRequestCheck(r SlowRequest, ms int64) error {
	_, err := s.db.Exec(`UPDATE slow_http_requests SET check_ms = ?, checked_at = ?
		WHERE id = ? AND at = ? AND at >= ? AND closed_at = ''`,
		ms, time.Now().UTC().Format(time.RFC3339), r.ID, r.At.UTC().Format(time.RFC3339), slowRequestCutoff())
	return err
}

func (s *Store) CloseSlowRequest(r SlowRequest) error {
	_, err := s.db.Exec(`UPDATE slow_http_requests SET closed_at = ?
		WHERE id = ? AND at = ? AND at >= ? AND closed_at = ''`,
		time.Now().UTC().Format(time.RFC3339), r.ID, r.At.UTC().Format(time.RFC3339), slowRequestCutoff())
	return err
}

func (s *Store) PruneSlowRequests() error {
	_, err := s.db.Exec(`DELETE FROM slow_http_requests WHERE at < ?`, slowRequestCutoff())
	return err
}

func slowRequestCutoff() string {
	return time.Now().UTC().Add(-slowRequestRetention).Format(time.RFC3339)
}
