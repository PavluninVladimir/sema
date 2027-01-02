package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

var ErrMemoryHistoryAccess = errors.New("доступ к истории сессий не выдан или изменился")

type MemoryHistoryScope struct {
	Device, Fingerprint, Agent, Path, Area string
	Consumer                               int64
}

type MemoryHistoryMessage struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Text   string `json:"text"`
	At     string `json:"at,omitempty"`
	Number int64  `json:"-"`
}

type MemoryHistorySession struct {
	ID int64
	MemoryHistoryScope
	Model, ExternalID, Updated string
	Ended                      bool
	Reviewed                   int64
}

func (s *Store) migrateMemoryHistory() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS memory_history_sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device TEXT NOT NULL, fingerprint TEXT NOT NULL, agent TEXT NOT NULL,
  path TEXT NOT NULL, consumer INTEGER NOT NULL, area TEXT NOT NULL,
  external_id TEXT NOT NULL, model TEXT NOT NULL,
  updated TEXT NOT NULL, ended INTEGER NOT NULL DEFAULT 0, reviewed INTEGER NOT NULL DEFAULT 0,
  UNIQUE(device, fingerprint, agent, path, consumer, area, external_id)
);
CREATE TABLE IF NOT EXISTS memory_history_messages (
  number INTEGER PRIMARY KEY AUTOINCREMENT,
  session INTEGER NOT NULL, external_id TEXT NOT NULL,
  role TEXT NOT NULL, body TEXT NOT NULL, search_body TEXT NOT NULL, at TEXT NOT NULL, received TEXT NOT NULL,
  UNIQUE(session, external_id)
);
CREATE INDEX IF NOT EXISTS memory_history_latest ON memory_history_sessions(updated DESC);
CREATE TRIGGER IF NOT EXISTS memory_history_delete_message AFTER DELETE ON memory_history_sessions
  BEGIN DELETE FROM memory_history_messages WHERE session=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS memory_history_delete_area AFTER DELETE ON memory_areas
  BEGIN DELETE FROM memory_history_sessions WHERE area=OLD.name; END;
CREATE TABLE IF NOT EXISTS memory_history_removed (
 device TEXT NOT NULL, agent TEXT NOT NULL, path TEXT NOT NULL, external_id TEXT NOT NULL,
 PRIMARY KEY(device,agent,path,external_id)
);
CREATE TABLE IF NOT EXISTS memory_history_permissions (
 id INTEGER PRIMARY KEY AUTOINCREMENT, device TEXT NOT NULL, fingerprint TEXT NOT NULL,
 agent TEXT NOT NULL, path TEXT NOT NULL, consumer INTEGER NOT NULL, area TEXT NOT NULL,
 approved INTEGER NOT NULL DEFAULT 0,
 UNIQUE(device,fingerprint,agent,path,consumer,area)
);
CREATE TRIGGER IF NOT EXISTS memory_history_remove_permissions AFTER DELETE ON memory_areas
 BEGIN DELETE FROM memory_history_permissions WHERE area=OLD.name; END;
`)
	return err
}

const memoryHistoryEligible = `SELECT 1 FROM memory_consumers AS c
JOIN memory_areas AS a ON a.name=? AND a.forget=0
JOIN agents AS d ON d.name=? AND d.fingerprint=? AND d.state='ok' AND d.role NOT IN ('шлюз','Шлюз')
WHERE c.id=? AND c.kind='mcp' AND c.name=?
AND (rtrim(c.path,'/')=? OR substr(?,1,length(rtrim(c.path,'/'))+1)=rtrim(c.path,'/')||'/') AND c.path NOT IN ('','/')
AND NOT EXISTS (SELECT 1 FROM memory_consumers AS closer WHERE closer.kind=c.kind AND closer.name=c.name
  AND length(rtrim(closer.path,'/'))>length(rtrim(c.path,'/'))
  AND (rtrim(closer.path,'/')=? OR substr(?,1,length(rtrim(closer.path,'/'))+1)=rtrim(closer.path,'/')||'/'))
AND EXISTS (SELECT 1 FROM json_each(c.areas) WHERE value=a.name)
AND EXISTS (SELECT 1 FROM json_each(d.allowed) WHERE value='память')
AND COALESCE((SELECT value FROM settings WHERE key='profile.mode'),'normal')='normal'`

const memoryHistoryGrant = memoryHistoryEligible + `
AND (a.confirm='auto' OR (a.confirm='ask' AND EXISTS (
 SELECT 1 FROM memory_history_permissions p WHERE p.device=d.name AND p.fingerprint=d.fingerprint
 AND p.consumer=c.id AND p.path=? AND p.area=a.name AND p.approved=1)))`

func historyScopeArgs(s MemoryHistoryScope) []any {
	return []any{s.Area, s.Device, s.Fingerprint, s.Consumer, s.Agent, s.Path, s.Path, s.Path, s.Path, s.Path}
}

func (s *Store) MemoryHistoryGranted(ctx context.Context, scope MemoryHistoryScope) (bool, error) {
	var allowed int
	err := s.db.QueryRowContext(ctx, memoryHistoryGrant, historyScopeArgs(scope)...).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) RequestMemoryHistory(ctx context.Context, scope MemoryHistoryScope) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO memory_history_permissions(device,fingerprint,agent,path,consumer,area)
		VALUES(?,?,?,?,?,?) ON CONFLICT(device,fingerprint,agent,path,consumer,area) DO NOTHING`,
		scope.Device, scope.Fingerprint, scope.Agent, scope.Path, scope.Consumer, scope.Area)
	return err
}

type MemoryHistoryPermission struct {
	ID int64
	MemoryHistoryScope
}

func (s *Store) MemoryHistoryPending(ctx context.Context) ([]MemoryHistoryPermission, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,device,agent,path,area FROM memory_history_permissions
		WHERE approved=0 ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHistoryPermission
	for rows.Next() {
		var p MemoryHistoryPermission
		if err := rows.Scan(&p.ID, &p.Device, &p.Agent, &p.Path, &p.Area); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ApproveMemoryHistory(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var scope MemoryHistoryScope
	err = tx.QueryRowContext(ctx, `SELECT device,fingerprint,agent,path,consumer,area FROM memory_history_permissions WHERE id=? AND approved=0`, id).
		Scan(&scope.Device, &scope.Fingerprint, &scope.Agent, &scope.Path, &scope.Consumer, &scope.Area)
	if err != nil {
		return ErrMemoryHistoryAccess
	}
	args := historyScopeArgs(scope)
	var allowed int
	err = tx.QueryRowContext(ctx, memoryHistoryEligible+` AND a.confirm='ask'`, args[:len(args)-1]...).Scan(&allowed)
	if err != nil {
		return ErrMemoryHistoryAccess
	}
	if _, err = tx.ExecContext(ctx, `UPDATE memory_history_permissions SET approved=1 WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MemoryHistoryRemoved(ctx context.Context, scope MemoryHistoryScope, externalID string) (bool, error) {
	var removed int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_history_removed WHERE device=? AND agent=? AND path=? AND external_id=?)`,
		scope.Device, scope.Agent, scope.Path, externalID).Scan(&removed)
	return removed != 0, err
}

func (s *Store) DeleteMemoryHistory(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_history_removed(device,agent,path,external_id)
		SELECT device,agent,path,external_id FROM memory_history_sessions WHERE id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM memory_history_sessions WHERE (device,agent,path,external_id) IN
		(SELECT device,agent,path,external_id FROM memory_history_removed) `); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AddMemoryHistory(ctx context.Context, session MemoryHistorySession, messages []MemoryHistoryMessage) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var allowed int
	err = tx.QueryRowContext(ctx, memoryHistoryGrant, historyScopeArgs(session.MemoryHistoryScope)...).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrMemoryHistoryAccess
	}
	if err != nil {
		return 0, err
	}
	var removed int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_history_removed WHERE device=? AND agent=? AND path=? AND external_id=?)`,
		session.Device, session.Agent, session.Path, session.ExternalID).Scan(&removed); err != nil {
		return 0, err
	}
	if removed != 0 {
		return 0, ErrMemoryHistoryAccess
	}
	key := []any{session.Device, session.Fingerprint, session.Agent, session.Path, session.Consumer, session.Area, session.ExternalID}
	args := append(key, session.Model, session.Updated, session.Ended)
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO memory_history_sessions
		(device,fingerprint,agent,path,consumer,area,external_id,model,updated,ended) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(device,fingerprint,agent,path,consumer,area,external_id) DO UPDATE SET
		updated=MAX(updated,excluded.updated),ended=MAX(ended,excluded.ended) RETURNING id`, args...).Scan(&id)
	if err != nil {
		return 0, err
	}
	stored := 0
	for _, m := range messages {
		res, err := tx.ExecContext(ctx, `INSERT INTO memory_history_messages(session,external_id,role,body,search_body,at,received)
			VALUES(?,?,?,?,?,?,?) ON CONFLICT(session,external_id) DO NOTHING`, id, m.ID, m.Role, m.Text, strings.ToLower(m.Text), m.At, session.Updated)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		stored += int(n)
	}
	return stored, tx.Commit()
}

// History is kept out of the replicated memory records and global search index.
func (s *Store) MemoryHistorySessions(ctx context.Context, limit int) ([]MemoryHistorySession, error) {
	return s.MemoryHistorySessionsBefore(ctx, 0, limit)
}

func (s *Store) MemoryHistorySessionsBefore(ctx context.Context, before int64, limit int) ([]MemoryHistorySession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,device,agent,path,area,model,updated,ended
		FROM memory_history_sessions WHERE (?=0 OR id<?) ORDER BY id DESC LIMIT ?`, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHistorySession
	for rows.Next() {
		var m MemoryHistorySession
		if err := rows.Scan(&m.ID, &m.Device, &m.Agent, &m.Path, &m.Area, &m.Model, &m.Updated, &m.Ended); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) MemoryHistorySession(ctx context.Context, id int64) (MemoryHistorySession, error) {
	m := MemoryHistorySession{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT device,fingerprint,agent,path,consumer,area,model,updated,ended,reviewed
		FROM memory_history_sessions WHERE id=?`, id).Scan(&m.Device, &m.Fingerprint, &m.Agent, &m.Path, &m.Consumer, &m.Area, &m.Model, &m.Updated, &m.Ended, &m.Reviewed)
	return m, err
}

func (s *Store) MemoryHistorySearch(ctx context.Context, session MemoryHistorySession, query string, before int64, limit int) ([]MemoryHistoryMessage, error) {
	args := append([]any{session.ID, session.Device, session.Fingerprint, session.Agent, session.Path, session.Consumer, session.Area},
		historyScopeArgs(session.MemoryHistoryScope)...)
	args = append(args, before, before, strings.ToLower(query), limit)
	rows, err := s.db.QueryContext(ctx, `SELECT external_id,role,body,at,number FROM memory_history_messages
		WHERE session IN (SELECT id FROM memory_history_sessions WHERE id=? AND device=? AND fingerprint=?
		AND agent=? AND path=? AND consumer=? AND area=?) AND EXISTS (`+memoryHistoryGrant+`)
		AND EXISTS (SELECT 1 FROM memory_areas WHERE name=(SELECT area FROM memory_history_sessions WHERE id=session)
		  AND (ttl_days<=0 OR julianday(COALESCE(NULLIF(at,''),received))>julianday('now')-ttl_days))
		AND (?=0 OR number<?) AND instr(search_body,?)>0 ORDER BY number DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHistoryMessage
	for rows.Next() {
		var m MemoryHistoryMessage
		if err := rows.Scan(&m.ID, &m.Role, &m.Text, &m.At, &m.Number); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ExpireMemoryHistory(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM memory_history_messages WHERE EXISTS (
		SELECT 1 FROM memory_history_sessions h JOIN memory_areas a ON a.name=h.area
		WHERE h.id=session AND a.ttl_days>0
		  AND julianday(COALESCE(NULLIF(at,''),received))<=julianday('now')-a.ttl_days)`)
	return err
}
