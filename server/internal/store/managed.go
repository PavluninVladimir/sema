package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ManagedNext uses the same revision comparison as a claim by an interactive client.
func (s *Store) ManagedNext(ctx context.Context, scope ExecutorScope, session string, limit int) (ExecutorStatus, error) {
	var q ExecutorRequest
	err := s.db.QueryRowContext(ctx, `SELECT a.id,e.revision FROM assignments a
 JOIN assignment_executor e ON e.assignment=a.id WHERE e.station=? AND e.project=? AND e.client=? AND a.state=?
 AND NOT EXISTS (SELECT 1 FROM assignments b JOIN assignment_executor x ON x.assignment=b.id
 WHERE x.station=e.station AND x.project=e.project AND x.client=e.client AND b.state=?)
 ORDER BY a.id LIMIT 1`, scope.Station, scope.Project, scope.Client, ExecReady, ExecBusy).Scan(&q.ID, &q.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ExecutorStatus{}, nil
	}
	if err != nil {
		return ExecutorStatus{}, err
	}
	q.Session, q.Operation, q.MaxTurns = session, "claim", limit
	return s.Executor(ctx, scope, q)
}

// InterruptManaged deliberately invalidates even a ready continuation. A new
// connection cannot silently resume work the owner has not reviewed.
func (s *Store) InterruptManaged(scope ExecutorScope) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	const affected = ` WHERE station=? AND project=? AND client=? AND assignment IN
 (SELECT id FROM assignments WHERE state IN (?,?))`
	args := []any{scope.Station, scope.Project, scope.Client, ExecReady, ExecBusy}
	if _, err = tx.Exec("UPDATE assignment_executor SET holder='',revision=revision+1"+affected, args...); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE assignments SET state=?, question=?,updated=? WHERE id IN (SELECT assignment FROM assignment_executor`+affected+")", append([]any{ExecPaused, "Связь или разрешение потеряны. Проверьте последний ход перед продолжением.", time.Now().UTC().Format(time.RFC3339)}, args...)...); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		s.touch(ScreenTasks)
	}
	return err
}

func (s *Store) ManagedBinding(id int64) (string, int64, bool) {
	var project string
	var revision int64
	if err := s.db.QueryRow("SELECT project, revision FROM assignment_executor WHERE assignment=?", id).Scan(&project, &revision); err != nil {
		return "", 0, false
	}
	key, ok := strings.CutPrefix(project, "managed/")
	return key, revision, ok
}
func (s *Store) ResumeManaged(ctx context.Context, id, revision int64, state, answer string) error {
	if revision < 1 {
		return errExec
	}
	return s.controlExecutor(ctx, id, state, "resume", answer, revision)
}

// При перезапуске нет прежних подключений, включая интерактивные MCP.
func (s *Store) RecoverManaged() error { return s.InterruptStation("") }

// Пустой отпечаток используется только до запуска обработки подключений.
func (s *Store) InterruptStation(fp string) error {
	rows, err := s.db.Query(`SELECT DISTINCT e.station,e.project,e.client
        FROM assignment_executor e JOIN assignments a ON a.id=e.assignment
        WHERE (?='' OR e.station=?) AND a.state IN (?,?)`, fp, fp, ExecBusy, ExecReady)
	if err != nil {
		return err
	}
	defer rows.Close()
	var scopes []ExecutorScope
	for rows.Next() {
		var v ExecutorScope
		if err := rows.Scan(&v.Station, &v.Project, &v.Client); err != nil {
			return err
		}
		scopes = append(scopes, v)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, v := range scopes {
		if err = s.InterruptManaged(v); err != nil {
			return err
		}
	}
	return nil
}
