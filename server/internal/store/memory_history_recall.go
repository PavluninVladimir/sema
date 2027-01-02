package store

import (
	"context"
	"strings"
)

// MemoryHistoryHit identifies an excerpt in the private session archive.
type MemoryHistoryHit struct {
	Session, Number int64
	Text, At        string
	Score           int
}

// RecallMemoryHistory checks the current grant and selects results in the
// same query, so a preceding check cannot outlive a permission revocation.
func (s *Store) RecallMemoryHistory(ctx context.Context, scope MemoryHistoryScope, terms []string, limit int) ([]MemoryHistoryHit, error) {
	if len(terms) == 0 || len(terms) > 8 || limit <= 0 || limit > 20 {
		return nil, nil
	}
	values := make([]string, len(terms))
	args := make([]any, 0, len(terms)+18)
	for i, term := range terms {
		if term == "" {
			return nil, nil
		}
		values[i] = "(?)"
		args = append(args, strings.ToLower(term))
	}
	args = append(args, scope.Device, scope.Fingerprint, scope.Agent, scope.Path, scope.Consumer, scope.Area)
	args = append(args, historyScopeArgs(scope)...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
WITH terms(term) AS (VALUES `+strings.Join(values, ",")+`),
matched AS (
  SELECT h.id AS session, m.number, m.body, COALESCE(NULLIF(m.at,''),m.received) AS stamp,
    (SELECT count(*) FROM terms WHERE instr(m.search_body, terms.term)>0) AS relevance
  FROM memory_history_sessions h
  JOIN memory_history_messages m ON m.session=h.id
  JOIN memory_areas a ON a.name=h.area
  WHERE h.device=? AND h.fingerprint=? AND h.agent=? AND h.path=? AND h.consumer=? AND h.area=?
    AND m.role IN ('user','assistant','action')
    AND (a.ttl_days<=0 OR julianday(COALESCE(NULLIF(m.at,''),m.received))>julianday('now')-a.ttl_days)
    AND EXISTS (`+memoryHistoryGrant+`)
)
SELECT session,number,body,stamp,relevance FROM matched
WHERE relevance>0 ORDER BY relevance DESC, number DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHistoryHit
	for rows.Next() {
		var hit MemoryHistoryHit
		if err := rows.Scan(&hit.Session, &hit.Number, &hit.Text, &hit.At, &hit.Score); err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}
