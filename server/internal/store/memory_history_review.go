package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

type MemoryHistoryCandidate struct {
	ID       int64
	Kind     string
	Text     string
	Model    string
	MemoryID int64
	Sources  []int64
	Approved bool
}

func (s *Store) migrateMemoryHistoryReview() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS memory_history_candidates (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session INTEGER NOT NULL,
  kind TEXT NOT NULL, body TEXT NOT NULL, sources TEXT NOT NULL, model TEXT NOT NULL,
  approved INTEGER NOT NULL DEFAULT 0, memory_id INTEGER NOT NULL DEFAULT 0, UNIQUE(session,kind,body)
);
CREATE TRIGGER IF NOT EXISTS memory_history_delete_candidates AFTER DELETE ON memory_history_sessions
  BEGIN DELETE FROM memory_history_candidates WHERE session=OLD.id; END;
`)
	return err
}

func (s *Store) AddMemoryHistoryCandidates(ctx context.Context, h MemoryHistorySession, proposals []MemoryHistoryCandidate, previous, through int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var allowed int
	if err = tx.QueryRowContext(ctx, memoryHistoryGrant, historyScopeArgs(h.MemoryHistoryScope)...).Scan(&allowed); err != nil {
		return 0, ErrMemoryHistoryAccess
	}
	if through > 0 {
		res, err := tx.ExecContext(ctx, `UPDATE memory_history_sessions SET reviewed=? WHERE id=? AND reviewed=?`, through, h.ID, previous)
		if err != nil {
			return 0, err
		}
		changed, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if changed != 1 {
			return 0, nil
		}
	}
	n := 0
	for _, p := range proposals {
		raw, err := json.Marshal(p.Sources)
		if err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_history_candidates(session,kind,body,sources,model)
			SELECT id,?,?,?,? FROM memory_history_sessions WHERE id=? AND device=? AND fingerprint=? AND agent=? AND path=? AND consumer=? AND area=?`,
			p.Kind, p.Text, string(raw), p.Model, h.ID, h.Device, h.Fingerprint, h.Agent, h.Path, h.Consumer, h.Area)
		if err != nil {
			return 0, err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		n += int(added)
	}
	return n, tx.Commit()
}

const candidateSourcesPresent = `NOT EXISTS (
	SELECT 1 FROM json_each(c.sources) src
	WHERE NOT EXISTS (SELECT 1 FROM memory_history_messages m
	  JOIN memory_history_sessions h ON h.id=m.session JOIN memory_areas a ON a.name=h.area
	  WHERE m.session=c.session AND m.number=src.value
	  AND (a.ttl_days<=0 OR julianday(COALESCE(NULLIF(m.at,''),m.received))>julianday('now')-a.ttl_days)))`

func (s *Store) MemoryHistoryCandidates(ctx context.Context, h MemoryHistorySession) ([]MemoryHistoryCandidate, error) {
	return s.MemoryHistoryCandidatesBefore(ctx, h, 0, 50)
}

func (s *Store) MemoryHistoryCandidatesBefore(ctx context.Context, h MemoryHistorySession, before int64, limit int) ([]MemoryHistoryCandidate, error) {
	args := append([]any{h.ID, before, before}, historyScopeArgs(h.MemoryHistoryScope)...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.kind,c.body,c.sources,c.approved,c.model,c.memory_id FROM memory_history_candidates c
		WHERE c.session=? AND (?=0 OR c.id<?) AND EXISTS (`+memoryHistoryGrant+`) AND `+candidateSourcesPresent+` ORDER BY c.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHistoryCandidate
	for rows.Next() {
		var p MemoryHistoryCandidate
		var raw string
		if err := rows.Scan(&p.ID, &p.Kind, &p.Text, &raw, &p.Approved, &p.Model, &p.MemoryID); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &p.Sources); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) MemoryHistoryCandidate(ctx context.Context, h MemoryHistorySession, id int64) (MemoryHistoryCandidate, error) {
	var p MemoryHistoryCandidate
	var raw string
	args := append([]any{id, h.ID}, historyScopeArgs(h.MemoryHistoryScope)...)
	err := s.db.QueryRowContext(ctx, `SELECT c.id,c.kind,c.body,c.sources,c.approved,c.model,c.memory_id FROM memory_history_candidates c
		WHERE c.id=? AND c.session=? AND EXISTS (`+memoryHistoryGrant+`) AND `+candidateSourcesPresent, args...).
		Scan(&p.ID, &p.Kind, &p.Text, &raw, &p.Approved, &p.Model, &p.MemoryID)
	if err != nil {
		return p, ErrMemoryHistoryAccess
	}
	return p, json.Unmarshal([]byte(raw), &p.Sources)
}

func (s *Store) SetMemoryHistoryCandidate(ctx context.Context, h MemoryHistorySession, p MemoryHistoryCandidate, approve bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	args := append([]any{p.ID, h.ID, p.Text}, historyScopeArgs(h.MemoryHistoryScope)...)
	condition := ` WHERE c.id=? AND c.session=? AND c.body=? AND EXISTS (` + memoryHistoryGrant + `) AND ` + candidateSourcesPresent
	var published int64
	var kind string
	var approved bool
	if err = tx.QueryRowContext(ctx, `SELECT c.kind,c.memory_id,c.approved FROM memory_history_candidates c `+condition, args...).Scan(&kind, &published, &approved); err != nil {
		return ErrMemoryHistoryAccess
	}
	if !approve {
		if approved {
			return errors.New("подтверждённый вывод сохраняет ссылку на историю; запись можно удалить в «Памяти»")
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM memory_history_candidates AS c`+condition, args...); err != nil {
			return err
		}
		return tx.Commit()
	}
	if published == 0 && (kind == MemFact || kind == MemLesson || kind == MemCrystal) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM memories WHERE area=? AND kind=? AND text=? AND status=? AND replaced=0 AND confirmed=1 LIMIT 1`,
			h.Area, kind, p.Text, MemOK).Scan(&published)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			agent := h.Agent
			if agent == "pi" {
				agent = "Pi"
			}
			source := fmt.Sprintf("%s · история сессии %d", agent, h.ID)
			sources, _ := json.Marshal([]string{source})
			var ttl int
			if err = tx.QueryRowContext(ctx, `SELECT ttl_days FROM memory_areas WHERE name=?`, h.Area).Scan(&ttl); err != nil {
				return err
			}
			now := time.Now().UTC()
			expires := ""
			if ttl > 0 {
				expires = now.AddDate(0, 0, ttl).Format(time.RFC3339)
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO memories(kind,area,text,status,agent,model,created,confirmed,sources,expires,graphed)
				VALUES(?,?,?,?,?,?,?,1,?,?,1) RETURNING id`, kind, h.Area, p.Text, MemOK, source, p.Model, now.Format(time.RFC3339), string(sources), expires).Scan(&published)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO memories_fts(rowid,text) VALUES(?,?)`, published, p.Text); err != nil {
				return err
			}
		case err != nil:
			return err
		}
	}
	args = append([]any{published}, args...)
	if _, err = tx.ExecContext(ctx, `UPDATE memory_history_candidates AS c SET approved=1,memory_id=?`+condition, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MemoryHistoryPublishedSource(ctx context.Context, id int64) (string, error) {
	var session, message int64
	err := s.db.QueryRowContext(ctx, `SELECT session,json_extract(sources,'$[0]') FROM memory_history_candidates
		WHERE memory_id=? AND approved=1 ORDER BY id DESC LIMIT 1`, id).Scan(&session, &message)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(session, 10) + ":source:" + strconv.FormatInt(message, 10), nil
}

func (s *Store) ExpireMemoryHistoryCandidates(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM memory_history_candidates AS c WHERE NOT (`+candidateSourcesPresent+`)`)
	return err
}

func (s *Store) MemoryHistoryMessage(ctx context.Context, h MemoryHistorySession, number int64) (MemoryHistoryMessage, error) {
	var m MemoryHistoryMessage
	args := append([]any{h.ID, number}, historyScopeArgs(h.MemoryHistoryScope)...)
	err := s.db.QueryRowContext(ctx, `SELECT m.external_id,m.role,m.body,m.at,m.number
	FROM memory_history_messages m JOIN memory_history_sessions h ON h.id=m.session JOIN memory_areas a ON a.name=h.area
	WHERE m.session=? AND m.number=? AND EXISTS (`+memoryHistoryGrant+`)
	AND (a.ttl_days<=0 OR julianday(COALESCE(NULLIF(m.at,''),m.received))>julianday('now')-a.ttl_days)`, args...).Scan(&m.ID, &m.Role, &m.Text, &m.At, &m.Number)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMemoryHistoryAccess
	}
	return m, err
}

func (s *Store) MemoryHistoryReviewQueue(ctx context.Context, idleBefore string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT h.id FROM memory_history_sessions h
		JOIN memory_consumers c ON c.id=h.consumer AND c.kind='mcp' AND c.name=h.agent
		JOIN memory_areas a ON a.name=h.area AND a.forget=0
		JOIN agents d ON d.name=h.device AND d.fingerprint=h.fingerprint AND d.state='ok'
		WHERE (h.ended=1 OR h.updated<?)
		AND EXISTS (SELECT 1 FROM memory_history_messages m WHERE m.session=h.id AND m.number>h.reviewed)
		AND EXISTS (SELECT 1 FROM json_each(c.areas) WHERE value=a.name)
		AND EXISTS (SELECT 1 FROM json_each(d.allowed) WHERE value='память')
		AND (a.confirm='auto' OR (a.confirm='ask' AND EXISTS (
		 SELECT 1 FROM memory_history_permissions p WHERE p.device=h.device AND p.fingerprint=h.fingerprint
		 AND p.consumer=h.consumer AND p.path=h.path AND p.area=h.area AND p.approved=1)))
		AND NOT EXISTS (SELECT 1 FROM memory_consumers closer WHERE closer.kind=c.kind AND closer.name=c.name
		  AND length(rtrim(closer.path,'/'))>length(rtrim(c.path,'/'))
		  AND substr(h.path||'/',1,length(rtrim(closer.path,'/'))+1)=rtrim(closer.path,'/')||'/')
		ORDER BY h.reviewed,h.updated,h.id LIMIT 4`, idleBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) MemoryHistoryReviewWindow(ctx context.Context, h MemoryHistorySession, limit int) ([]MemoryHistoryMessage, error) {
	args := append([]any{h.ID, h.Reviewed}, historyScopeArgs(h.MemoryHistoryScope)...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT m.external_id,m.role,m.body,m.at,m.number
	FROM memory_history_messages m JOIN memory_history_sessions h ON h.id=m.session JOIN memory_areas a ON a.name=h.area
	WHERE m.session=? AND m.number>? AND EXISTS (`+memoryHistoryGrant+`)
	AND (a.ttl_days<=0 OR julianday(COALESCE(NULLIF(m.at,''),m.received))>julianday('now')-a.ttl_days)
	ORDER BY m.number LIMIT ?`, args...)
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
