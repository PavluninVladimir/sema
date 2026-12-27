package store

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"slices"
	"testing"
	"time"
)

func TestFederationRestartAndRollback(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	before := node(t, b)
	fedCheck(t, b.Leader(g, id))
	q := req(t, a, g, "tasks.count")
	grant(t, b, id, "in", q, "allow")
	_, e := b.Accept(ctx, id, q)
	fedCheck(t, e)
	var path string
	fedCheck(t, b.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	box := b.s.box
	fedCheck(t, b.s.Close())
	s, e := Open(path)
	fedCheck(t, e)
	defer s.Close()
	s.UseSecretBox(box)
	b = s.newFedForTest()
	if node(t, b) != before || b.View().Groups[0].Leader != id {
		t.Fatal("identity/leader")
	}
	j, _, e := b.job(q.ID)
	fedCheck(t, e)
	if j.Status != "queued" || j.Deadline != q.Deadline {
		t.Fatal(j)
	}
	b.Enabled = func() bool { return false }
	if !errors.Is(b.Run(ctx, q.ID), ErrFWait) {
		t.Fatal("rollback")
	}
	fedCheck(t, s.CreateTask(&Task{Title: "локально", ChatID: 7, Kind: "prompt"}))
	b.Enabled = func() bool { return true }
	fedCheck(t, b.Run(ctx, q.ID))
	out, e := b.Result(q.ID)
	fedCheck(t, e)
	if out.Status != "completed" || *out.Items[0].Count != 1 {
		t.Fatal(out)
	}
	// Force the index migration to fail after creating tables. SQLite should roll back DDL.
	_, e = s.db.Exec("DROP TABLE federation_attempts; DROP TABLE federation_profiles; CREATE TABLE federation_attempts(broken INTEGER)")
	fedCheck(t, e)
	if s.migrateFederation() == nil {
		t.Fatal("expected broken schema")
	}
	var n int
	fedCheck(t, s.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name='federation_profiles'").Scan(&n))
	if n != 0 {
		t.Fatal("partial migration")
	}
	_, e = s.db.Exec("DROP TABLE federation_attempts")
	fedCheck(t, e)
	fedCheck(t, s.migrateFederation())
}
func TestFederationCancelAndRetries(t *testing.T) {
	a, b, g := linked(t)
	id := node(t, b).ID
	ctx := context.Background()
	q := req(t, a, g, "tasks.count")
	grant(t, b, node(t, a).ID, "in", q, "allow")
	grant(t, a, id, "out", q, "allow")
	fedCheck(t, a.SetLimit("parallel", 1))
	_, e := a.Submit(ctx, id, q)
	fedCheck(t, e)
	if !errors.Is(a.Run(ctx, q.ID), ErrFWait) {
		t.Fatal("delivery")
	}
	fedCheck(t, a.Cancel(q.ID))
	fedCheck(t, b.Run(ctx, q.ID))
	out, e := b.Result(q.ID)
	fedCheck(t, e)
	if out.Status != "cancelled" {
		t.Fatal(out)
	}
	q.ID = uuid.NewString()
	_, e = a.Submit(ctx, id, q)
	fedCheck(t, e)
	fedCheck(t, a.SetLimit("attempts", 2))
	a.Relay = nil
	if !errors.Is(a.Run(ctx, q.ID), ErrFWait) {
		t.Fatal("retry")
	}
	fedCheck(t, a.Run(ctx, q.ID))
	out, e = a.Result(q.ID)
	fedCheck(t, e)
	if out.Status != "reconciliation_required" {
		t.Fatal(out)
	}
}
func TestFederationFacts(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	area := MemoryArea{Name: "research", Title: "Проект", Confirm: "ask"}
	fedCheck(t, b.s.SaveMemoryArea(&area))
	_, e := b.s.db.Exec("INSERT INTO memories(id,area,kind,text,confirmed,agent,created) VALUES(1001,'research','fact','данные',1,'local',?),(1002,'research','fact','черновик',0,'local',?)", time.Now().Format(time.RFC3339), time.Now().Format(time.RFC3339))
	fedCheck(t, e)
	for _, op := range []string{"memory.get", "memory.search"} {
		q := req(t, a, g, op)
		q.Resource = area.Name
		if op == "memory.get" {
			q.Record = "1001"
		}
		grant(t, b, id, "in", q, "allow")
		area.Outbound = false
		fedCheck(t, b.s.SaveMemoryArea(&area))
		if _, e = b.Accept(ctx, id, q); e == nil {
			t.Fatal("private area")
		}
		area.Outbound = true
		fedCheck(t, b.s.SaveMemoryArea(&area))
		_, e = b.Accept(ctx, id, q)
		fedCheck(t, e)
		fedCheck(t, b.Run(ctx, q.ID))
		out, e := b.Result(q.ID)
		fedCheck(t, e)
		if len(out.Items) != 1 || out.Items[0].Text != "данные" {
			t.Fatal(out)
		}
		area.Outbound = false
		fedCheck(t, b.s.SaveMemoryArea(&area))
		if _, e = b.Result(q.ID); e == nil {
			t.Fatal("revoked")
		}
	}
}

func TestFederationLostReceipt(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, b).ID
	q := req(t, a, g, "event.notice")
	q.Change = &Change{Origin: q.Path[0], Owner: q.Path[0], Record: "event", Version: 1, ChangedAt: time.Now().Unix(), Expires: q.Deadline, Value: "event"}
	grant(t, a, id, "out", q, "allow")
	gid := grant(t, b, q.Path[0], "in", q, "allow")
	fedCheck(t, b.Subscribe(gid, q.Deadline))
	_, e := a.Submit(ctx, id, q)
	fedCheck(t, e)
	relay := a.Relay
	a.Relay = func(c context.Context, agent string, p Packet) (Packet, error) {
		_, err := relay(c, agent, p)
		fedCheck(t, err)
		return Packet{}, context.DeadlineExceeded
	}
	if !errors.Is(a.Run(ctx, q.ID), ErrFWait) {
		t.Fatal("receipt")
	}
	fedCheck(t, b.Run(ctx, q.ID))
	a.Relay = relay
	fedCheck(t, a.Run(ctx, q.ID))
	if len(b.Copies()) != 1 {
		t.Fatal("lost event")
	}
	_, e = a.s.db.Exec("UPDATE federation_requests SET status='reconciliation_required',result='' WHERE id=?", q.ID)
	fedCheck(t, e)
	fedCheck(t, a.Reconcile(q.ID))
	out, e := a.Result(q.ID)
	fedCheck(t, e)
	if out.Status != "completed" || len(b.Copies()) != 1 {
		t.Fatal(out)
	}
}

func TestFederationHealth(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	q := req(t, a, g, "model.count")
	q.Model = "local"
	b.Models = func(string) bool { return true }
	b.Model = func(context.Context, string, string) (string, error) { return "1", nil }
	grant(t, b, id, "in", q, "allow")
	_, e := b.Accept(ctx, id, q)
	fedCheck(t, e)
	if b.View().Pending != 1 {
		t.Fatal("pending")
	}
	before, ok := b.s.FederationTrace(q.ID)
	if !ok {
		t.Fatal("queue")
	}
	fedCheck(t, b.Run(ctx, q.ID))
	after, ok := b.s.FederationTrace(q.ID)
	if !ok || after == before {
		t.Fatal("trace")
	}
	v := b.View()
	if v.Pending != 0 || v.Cost != q.Cost || len(v.History) < 2 || v.History[0].Bytes == 0 {
		t.Fatal(v)
	}
	agent, ok := b.s.Agent("relay")
	if !ok {
		t.Fatal("agent")
	}
	agent.Fingerprint = "changed"
	fedCheck(t, b.s.SaveAgent(agent))
	if a.Ping(ctx, node(t, b).ID) == nil {
		t.Fatal("certificate")
	}
	if _, e = b.Result(q.ID); e == nil {
		t.Fatal("pin")
	}
}

func TestFederationLocalLatency(t *testing.T) {
	a, b, _ := linked(t)
	peer := node(t, b).ID
	started := make(chan struct{})
	a.Relay = func(c context.Context, _ string, _ Packet) (Packet, error) {
		close(started)
		<-c.Done()
		return Packet{}, c.Err()
	}
	for _, mode := range []string{"off", "on", "stalled"} {
		a.Enabled = func() bool { return mode != "off" }
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		done := make(chan struct{})
		if mode == "stalled" {
			go func() { defer close(done); _ = a.Ping(ctx, peer) }()
			select {
			case <-started:
			case <-ctx.Done():
				cancel()
				t.Fatal("relay")
			}
		}
		var samples []time.Duration
		for range 100 {
			start := time.Now()
			if _, ok := a.s.Agent("relay"); !ok {
				cancel()
				t.Fatal("local lookup")
			}
			samples = append(samples, time.Since(start))
		}
		cancel()
		if mode == "stalled" {
			<-done
		}
		slices.Sort(samples)
		t.Logf("local agent lookup %s p50=%v p95=%v", mode, samples[49], samples[94])
	}
}
