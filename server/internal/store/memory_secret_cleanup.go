package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const threadfinCleanupArea = "project-threadfin"

// ThreadfinMemoryCleanup reports only counts. Blockers require an explicit
// remediation plan before retrying cleanup.
type ThreadfinMemoryCleanup struct {
	Targets          int
	ProtectedLessons int
	RelatedRecords   int
	SessionReview    int
	RetainedMatches  int
	SharedGraphNodes int
	ConfirmedTargets int
	ProfileCopies    int
	MixedSessions    int
	Removed          int
}

var ErrThreadfinMemoryCleanupBlocked = errors.New("threadfin memory cleanup blocked")

// CleanupThreadfinMemoryAfterVault prepares or applies the fixed local cleanup.
// Apply requires a trusted caller that verified the Vault import and its readback
// for this database. original holds the verified source texts in process memory
// so any source changes since import will abort the transaction.
// Dry run performs no writes. No source text is returned or logged.
func (s *Store) CleanupThreadfinMemoryAfterVault(ctx context.Context, apply bool, original map[int64]string) (ThreadfinMemoryCleanup, error) {
	var report ThreadfinMemoryCleanup
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()

	const targets = `SELECT id, text, session_id, supersedes, confirmed FROM memories WHERE area = :area AND id BETWEEN 3 AND 10`
	const affectedSessions = `SELECT id FROM memory_sessions WHERE id IN (SELECT session_id FROM target) OR crystal IN (SELECT id FROM target)`
	const graphNodes = `SELECT from_id FROM memory_edges WHERE memory_id IN (SELECT id FROM target)
		UNION SELECT to_id FROM memory_edges WHERE memory_id IN (SELECT id FROM target)`
	const dependsOnTarget = `EXISTS (SELECT 1 FROM memory_edges e
		WHERE (e.from_id = n.id OR e.to_id = n.id) AND e.memory_id NOT IN (SELECT id FROM target))`
	const graphCandidates = `n.id IN (` + graphNodes + `)`
	const prefix = `WITH target AS (` + targets + `) `
	area := sql.Named("area", threadfinCleanupArea)
	err = tx.QueryRowContext(ctx, prefix+`SELECT
		(SELECT count(*) FROM target),
		(SELECT count(*) FROM memories WHERE area = :area AND id = 11 AND kind = :lesson),
		(SELECT count(*) FROM memories WHERE id NOT IN (SELECT id FROM target)
			AND (supersedes IN (SELECT id FROM target) OR id IN (SELECT supersedes FROM target WHERE supersedes > 0) OR
				(session_id IN (`+affectedSessions+`) AND NOT (area = :area AND id BETWEEN 11 AND 14)))),
		(SELECT count(*) FROM memories WHERE area = :area AND id BETWEEN 11 AND 14 AND session_id IN (`+affectedSessions+`)),
		(SELECT count(*) FROM memory_nodes n WHERE `+graphCandidates+` AND (n.area <> :area OR `+dependsOnTarget+`)),
		(SELECT count(*) FROM target WHERE confirmed <> 0),
		(SELECT count(*) FROM federation_profile_memory_receive WHERE area = :area AND items <> '[]'),
		(SELECT count(*) FROM memory_sessions WHERE id IN (`+affectedSessions+`)
			AND (ended = '' OR (crystal > 0 AND crystal NOT IN (SELECT id FROM target))))`,
		area, sql.Named("lesson", MemLesson)).Scan(&report.Targets, &report.ProtectedLessons,
		&report.RelatedRecords, &report.SessionReview, &report.SharedGraphNodes, &report.ConfirmedTargets, &report.ProfileCopies, &report.MixedSessions)
	if err != nil {
		return report, fmt.Errorf("inspect cleanup scope: %w", err)
	}

	if report.Targets != 8 || report.ProtectedLessons != 1 || report.RelatedRecords != 0 ||
		report.SharedGraphNodes != 0 || report.ConfirmedTargets != 0 || report.ProfileCopies != 0 || report.MixedSessions != 0 {
		return report, ErrThreadfinMemoryCleanupBlocked
	}
	if len(original) > 0 {
		report.RetainedMatches, err = countThreadfinRetainedMatches(ctx, tx, original)
		if err != nil || report.RetainedMatches != 0 {
			return report, ErrThreadfinMemoryCleanupBlocked
		}
	}
	if !apply {
		return report, nil
	}

	if len(original) != report.Targets {
		return report, ErrThreadfinMemoryCleanupBlocked
	}
	for id := int64(3); id <= 10; id++ {
		expected, ok := original[id]
		if !ok || expected == "" {
			return report, ErrThreadfinMemoryCleanupBlocked
		}
		var unchanged bool
		err := tx.QueryRowContext(ctx, prefix+`SELECT EXISTS(SELECT 1 FROM target WHERE id = :id AND text = :original)`,
			area, sql.Named("id", id), sql.Named("original", expected)).Scan(&unchanged)
		if err != nil || !unchanged {
			return report, ErrThreadfinMemoryCleanupBlocked
		}
	}

	changes := []string{
		`UPDATE memory_sessions SET summary = '', crystal = -1 WHERE id IN (` + affectedSessions + `)`,
		// Remember, confirm, correct and forget events may contain the first
		// 100 Unicode characters of the entry even when no session was logged.
		`UPDATE memory_log SET detail = '' WHERE (session_id IN (` + affectedSessions + `) OR
			(area = :area AND action IN ('remember','forget') AND EXISTS
				(SELECT 1 FROM target WHERE text <> '' AND instr(memory_log.detail, substr(text, 1, 100)) > 0)))`,
		`DELETE FROM memory_nodes AS n WHERE ` + graphCandidates + ` AND n.area = :area AND NOT ` + dependsOnTarget,
		`DELETE FROM memory_edges WHERE memory_id IN (SELECT id FROM target)`,
		`DELETE FROM memory_places WHERE memory_id IN (SELECT id FROM target)`,
		`DELETE FROM memory_vectors WHERE memory_id IN (SELECT id FROM target)`,
		`DELETE FROM memories_fts WHERE rowid IN (SELECT id FROM target)`,
		`DELETE FROM memories WHERE id IN (SELECT id FROM target)`,
	}
	for i, change := range changes {
		if _, err := tx.ExecContext(ctx, prefix+change, area); err != nil {
			return report, fmt.Errorf("clean memory step %d: %w", i+1, err)
		}
	}
	var remaining int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM memories WHERE area = ? AND id BETWEEN 3 AND 10`, threadfinCleanupArea).Scan(&remaining); err != nil {
		return report, err
	}
	if remaining != 0 {
		return report, ErrThreadfinMemoryCleanupBlocked
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	report.Removed = report.Targets
	return report, nil
}

// Restrict matching to substantial tokens or explicitly labeled values. Treat
// ambiguous matches as blockers, and never output fragments or record text.
var threadfinValueTokens = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_.@/+~%=-]*`)
var threadfinLabeledValues = regexp.MustCompile(`(?im)(?:password|passphrase|secret|token|key|пароль|секрет|токен|ключ)\s*[:=]\s*["']?([^\s"',;]+)`)

func countThreadfinRetainedMatches(ctx context.Context, tx *sql.Tx, original map[int64]string) (int, error) {
	fragments := make(map[string]struct{})
	for _, content := range original {
		for _, match := range threadfinLabeledValues.FindAllStringSubmatch(content, -1) {
			if len(match[1]) >= 4 {
				fragments[strings.ToLower(match[1])] = struct{}{}
			}
		}
		for _, token := range threadfinValueTokens.FindAllString(content, -1) {
			token = strings.ToLower(strings.Trim(token, "."))
			if len(token) >= 16 {
				for i := 0; i+16 <= len(token); i++ {
					fragments[token[i:i+16]] = struct{}{}
				}
			} else if len(token) >= 8 && strings.ContainsAny(token, "0123456789@/+~%=") {
				fragments[token] = struct{}{}
			}
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT text, sources FROM memories WHERE area = ? AND id BETWEEN 11 AND 14`, threadfinCleanupArea)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var found int
	for rows.Next() {
		var text, sources string
		if err := rows.Scan(&text, &sources); err != nil {
			return 0, err
		}
		value := strings.ToLower(text + "\n" + sources)
		for fragment := range fragments {
			if strings.Contains(value, fragment) {
				found++
				break
			}
		}
	}
	return found, rows.Err()
}
