package store

import (
	"context"
	"errors"
	"testing"
)

func threadfinCleanupFixture(t *testing.T) (*Store, func(string, ...any)) {
	t.Helper()
	st := testStore(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO memory_sessions (id, consumer_id, agent, started, ended, summary, crystal)
		VALUES (1, 0, 'test', 'start', 'end', 'syntheticsecret summary', 3)`)
	for id := 3; id <= 14; id++ {
		kind, sample := MemFact, "syntheticsecret text"
		if id == 11 {
			kind, sample = MemLesson, "keep this lesson"
		} else if id > 11 {
			kind, sample = MemObservation, "keep this observation"
		}
		exec(`INSERT INTO memories(id, area, kind, text, session_id, agent, created) VALUES (?, ?, ?, ?, 1, 'test', 'date')`,
			id, threadfinCleanupArea, kind, sample)
		exec(`INSERT INTO memories_fts(rowid, text) VALUES (?, ?)`, id, sample)
		exec(`INSERT INTO memory_vectors(memory_id, vector) VALUES (?, x'01')`, id)
		exec(`INSERT INTO memory_places(memory_id, added) VALUES (?, 'date')`, id)
	}
	exec(`INSERT INTO memory_nodes(id, area, type, name) VALUES (1, ?, 'test', 'n1'), (2, ?, 'test', 'n2')`,
		threadfinCleanupArea, threadfinCleanupArea)
	exec(`INSERT INTO memory_edges(from_id,to_id,relation,memory_id) VALUES (1,2,'test',3)`)
	exec(`INSERT INTO memory_log(consumer, area, action, detail, granted, session_id, at)
		VALUES ('test', ?, 'remember', 'remember: syntheticsecret text', 1, 0, 'date'),
		       ('test', ?, 'remember', 'keep unrelated', 1, 0, 'date'),
		       ('test', ?, 'session', 'derived summary', 1, 1, 'date')`, threadfinCleanupArea, threadfinCleanupArea, threadfinCleanupArea)
	return st, exec
}

func threadfinCleanupCount(t *testing.T, st *Store, query string, want int) {
	t.Helper()
	var got int
	if err := st.db.QueryRow(query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: count %d want %d, error %v", query, got, want, err)
	}
}

func threadfinCleanupOriginal() map[int64]string {
	original := make(map[int64]string)
	for id := int64(3); id <= 10; id++ {
		original[id] = "syntheticsecret text"
	}
	return original
}

func TestThreadfinMemoryCleanup(t *testing.T) {
	st, _ := threadfinCleanupFixture(t)
	ctx := context.Background()
	report, err := st.CleanupThreadfinMemoryAfterVault(ctx, false, threadfinCleanupOriginal())
	if err != nil || report.Targets != 8 || report.Removed != 0 {
		t.Fatalf("dry run: %+v, %v", report, err)
	}
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories`, 12)
	report, err = st.CleanupThreadfinMemoryAfterVault(ctx, true, threadfinCleanupOriginal())
	if err != nil || report.Removed != 8 {
		t.Fatalf("apply: %+v, %v", report, err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM memories WHERE id BETWEEN 3 AND 10`,
		`SELECT count(*) FROM memories_fts WHERE memories_fts MATCH 'syntheticsecret'`,
		`SELECT count(*) FROM memory_vectors WHERE memory_id BETWEEN 3 AND 10`,
		`SELECT count(*) FROM memory_places WHERE memory_id BETWEEN 3 AND 10`,
		`SELECT count(*) FROM memory_edges`,
		`SELECT count(*) FROM memory_nodes`,
		`SELECT count(*) FROM memory_sessions WHERE summary <> '' OR crystal <> -1`,
	} {
		threadfinCleanupCount(t, st, query, 0)
	}
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories WHERE id=11 AND kind='lesson' AND text='keep this lesson'`, 1)
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories WHERE id BETWEEN 12 AND 14`, 3)
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memory_log WHERE detail='keep unrelated'`, 1)
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memory_log WHERE detail=''`, 2)
}

func TestThreadfinMemoryCleanupBlocksReplicationAndRollsBack(t *testing.T) {
	st, exec := threadfinCleanupFixture(t)
	ctx := context.Background()
	exec(`INSERT INTO federation_profile_memory_receive(peer,area,binding,revision,items) VALUES ('peer', ?, 'binding','rev','[{}]')`, threadfinCleanupArea)
	report, err := st.CleanupThreadfinMemoryAfterVault(ctx, true, threadfinCleanupOriginal())
	if !errors.Is(err, ErrThreadfinMemoryCleanupBlocked) || report.ProfileCopies != 1 {
		t.Fatalf("nonempty replica: %+v, %v", report, err)
	}
	exec(`UPDATE federation_profile_memory_receive SET items='[]'`)
	original := threadfinCleanupOriginal()
	original[6] = "stale verification"
	if _, err := st.CleanupThreadfinMemoryAfterVault(ctx, true, original); !errors.Is(err, ErrThreadfinMemoryCleanupBlocked) {
		t.Fatalf("changed source did not block cleanup: %v", err)
	}
	exec(`CREATE TRIGGER test_cleanup_failure BEFORE DELETE ON memories WHEN OLD.id = 7 BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`)
	if report, err := st.CleanupThreadfinMemoryAfterVault(ctx, true, threadfinCleanupOriginal()); err == nil || report.Removed != 0 {
		t.Fatalf("expected rollback: %+v, %v", report, err)
	}
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories`, 12)
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories_fts WHERE memories_fts MATCH 'syntheticsecret'`, 8)
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memory_sessions WHERE crystal=3 AND summary<>''`, 1)
}

func TestThreadfinMemoryCleanupPreservesMatchingDerivative(t *testing.T) {
	st, exec := threadfinCleanupFixture(t)
	exec(`UPDATE memories SET text = 'token: alpha-7A09Cdef0123456789' WHERE id = 5`)
	exec(`UPDATE memories SET text = 'derived 7A09Cdef0123456789 fragment' WHERE id = 12`)
	original := threadfinCleanupOriginal()
	original[5] = "token: alpha-7A09Cdef0123456789"
	report, err := st.CleanupThreadfinMemoryAfterVault(context.Background(), true, original)
	if !errors.Is(err, ErrThreadfinMemoryCleanupBlocked) || report.RetainedMatches != 1 || report.Removed != 0 {
		t.Fatalf("matching derivative: %+v, %v", report, err)
	}
	threadfinCleanupCount(t, st, `SELECT count(*) FROM memories`, 12)
}
