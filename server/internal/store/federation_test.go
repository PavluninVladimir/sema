package store

import (
	"context"

	"errors"

	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/google/uuid"
)

func fedCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testFed(t *testing.T) *Federation {
	t.Helper()
	st := testStore(t)
	b, e := secret.New(uuid.NewString())
	fedCheck(t, e)
	st.UseSecretBox(b)
	fedCheck(t, st.SaveSecret(&Secret{Name: "agents:root-cert", Kind: SecretOther}, uuid.NewString()))
	fedCheck(t, st.SaveAgent(&Agent{Name: "relay", State: AgentOK, Fingerprint: "local", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
	f := st.NewFederation()
	f.Enabled = func() bool { return true }
	f.Online = func(string) bool { return true }
	f.Safe = func(s string) bool { return !strings.Contains(s, "PRIVATE") }
	return f
}
func node(t *testing.T, f *Federation) FedNode {
	t.Helper()
	n, e := f.Identity()
	fedCheck(t, e)
	return n
}
func joinFed(t *testing.T, a, b *Federation, g string) {
	t.Helper()
	ctx := context.Background()
	na, nb := node(t, a), node(t, b)
	code, e := a.Invite("relay", g, time.Minute)
	fedCheck(t, e)
	_, e = b.Join(ctx, "relay", code)
	fedCheck(t, e)
	if b.Ping(ctx, na.ID) == nil {
		t.Fatal("нет согласия")
	}
	fedCheck(t, a.Confirm(ctx, nb.ID, nb.Fingerprint()))
	if b.Ping(ctx, na.ID) == nil {
		t.Fatal("одно согласие")
	}
	fedCheck(t, b.Confirm(ctx, na.ID, na.Fingerprint()))
	fedCheck(t, a.Ping(ctx, nb.ID))
}
func fedNet(t *testing.T, nodes ...*Federation) {
	addr := map[string]*Federation{}
	for _, f := range nodes {
		addr[node(t, f).Address] = f
	}
	for _, f := range nodes {
		f.Relay = func(c context.Context, _ string, p Packet) (Packet, error) {
			dst := addr[p.To]
			if dst == nil {
				return Packet{}, ErrFederation
			}
			return dst.Receive(c, "relay", p)
		}
	}
}
func linked(t *testing.T) (*Federation, *Federation, string) {
	t.Helper()
	a, b := testFed(t), testFed(t)
	fedNet(t, a, b)
	g, e := a.NewGroup("Работа")
	fedCheck(t, e)
	joinFed(t, a, b, g)
	return a, b, g
}
func req(t *testing.T, a *Federation, g, op string) Request {
	t.Helper()
	c, ok := a.capability(op)
	if !ok {
		t.Fatal(op)
	}
	return Request{ID: uuid.NewString(), Correlation: uuid.NewString(), Group: g, Operation: op, Version: c.Version, Resource: "7", User: "owner", Purpose: "review", Class: "project", Deadline: time.Now().Unix() + 120, Cost: c.Cost, Fields: c.Fields, Path: []string{node(t, a).ID}}
}
func grant(t *testing.T, f *Federation, peer, dir string, q Request, mode string) string {
	t.Helper()
	id, e := f.Grant(FedRule{Peer: peer, Group: q.Group, Direction: dir, Operation: q.Operation, Version: q.Version, Resource: q.Resource, Mode: mode, User: q.User, Purpose: q.Purpose, Class: q.Class, Fields: q.Fields, Until: q.Deadline + 60, Remaining: 10, Balance: 100, Bytes: 32000, Model: q.Model})
	fedCheck(t, e)
	return id
}
func TestFederationMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, e := Open(path)
	fedCheck(t, e)
	_, e = s.db.Exec("DROP TABLE federation_nodes; DROP TABLE federation_invitations;INSERT INTO settings(key,value) VALUES ('before','preserved')")
	fedCheck(t, e)
	fedCheck(t, s.Close())
	s, e = Open(path)
	fedCheck(t, e)
	defer s.Close()
	fedCheck(t, s.migrateFederation())
	if s.Setting("before", "") != "preserved" {
		t.Fatal("данные потеряны")
	}
	var n int
	fedCheck(t, s.db.QueryRow("SELECT COUNT(*) FROM federation_grants").Scan(&n))
	if n != 0 {
		t.Fatal("миграция выдала права")
	}
}
func TestFederationInviteRace(t *testing.T) {
	a, b, c := testFed(t), testFed(t), testFed(t)
	fedNet(t, a, b, c)
	g, e := a.NewGroup("Проект")
	fedCheck(t, e)
	code, e := a.Invite("relay", g, time.Minute)
	fedCheck(t, e)
	var wg sync.WaitGroup
	var won atomic.Int32
	for _, f := range []*Federation{b, c} {
		wg.Go(func() {
			if _, e := f.Join(context.Background(), "relay", code); e == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("кандидатов %d", won.Load())
	}
	code, e = a.Invite("relay", g, time.Minute)
	fedCheck(t, e)
	_, e = a.s.db.Exec("UPDATE federation_invitations SET until_at=1")
	fedCheck(t, e)
	if _, e = b.Join(context.Background(), "relay", code); e == nil {
		t.Fatal("просроченный код")
	}
	code, e = a.Invite("relay", g, time.Minute)
	fedCheck(t, e)
	var digest string
	fedCheck(t, a.s.db.QueryRow("SELECT digest FROM federation_invitations ORDER BY until_at DESC LIMIT 1").Scan(&digest))
	fedCheck(t, a.RevokeInvite(digest))
	if _, e = c.Join(context.Background(), "relay", code); e == nil {
		t.Fatal("отозванный код")
	}
}
func TestFederationWireGuards(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	nb := node(t, b)
	if node(t, a) != node(t, a.s.newFedForTest()) {
		t.Fatal("личность изменилась")
	}
	p, e := a.pack(nb, uuid.NewString(), FedMessage{Operation: "ping"})
	fedCheck(t, e)
	_, e = b.Receive(ctx, "relay", p)
	fedCheck(t, e)
	if _, e = b.Receive(ctx, "relay", p); e == nil {
		t.Fatal("повтор")
	}
	p.V = 2
	if _, e = b.Receive(ctx, "relay", p); !errors.Is(e, ErrFVersion) {
		t.Fatal(e)
	}
	p.V = 1
	p.ID = uuid.NewString()
	if _, e = b.Receive(ctx, "relay", p); e == nil {
		t.Fatal("чужая подпись")
	}
	p.To = "https://invalid"
	if _, e = b.Receive(ctx, "relay", p); e == nil {
		t.Fatal("подмена адреса")
	}
	for _, raw := range []string{`{"ID":"x","id":"y"}`, `{"unexpected":1}`, `{}{}`, `{"ID":[[[[]]]]}`} {
		if Strict([]byte(raw), &Request{}, 3) == nil {
			t.Fatal(raw)
		}
	}
	q := req(t, a, g, "tasks.count")
	grant(t, b, node(t, a).ID, "in", q, "allow")
	q.Path = append(q.Path, nb.ID)
	if _, e = b.Accept(ctx, node(t, a).ID, q); e == nil {
		t.Fatal("цикл")
	}
	fedCheck(t, a.Revoke(nb.ID))
	if a.Ping(ctx, nb.ID) == nil {
		t.Fatal("связь осталась")
	}
	old := node(t, a)
	fedCheck(t, a.Rotate())
	if old.Key == node(t, a).Key {
		t.Fatal("не сменился ключ")
	}
}
func (s *Store) newFedForTest() *Federation {
	f := s.NewFederation()
	f.Enabled = func() bool { return true }
	return f
}
func TestFederationEndToEnd(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	na, nb := node(t, a), node(t, b)
	for _, chat := range []int64{7, 8} {
		fedCheck(t, b.s.CreateTask(&Task{Title: "проект", Prompt: "PRIVATE", ChatID: chat, Kind: "prompt"}))
	}
	for _, op := range []string{"tasks.count", "tasks.search", "tasks.get"} {
		q := req(t, a, g, op)
		q.Record = "1"
		if _, e := a.Submit(ctx, nb.ID, q); e == nil {
			t.Fatal("нет разрешения")
		}
		grant(t, a, nb.ID, "out", q, "allow")
		gid := grant(t, b, na.ID, "in", q, "allow")
		_, e := a.Submit(ctx, nb.ID, q)
		fedCheck(t, e)
		if !errors.Is(a.Run(ctx, q.ID), ErrFWait) {
			t.Fatal("не дождался очереди")
		}
		fedCheck(t, b.Run(ctx, q.ID))
		fedCheck(t, a.Run(ctx, q.ID))
		out, e := a.Result(q.ID)
		fedCheck(t, e)
		if len(out.Items) != 1 || strings.Contains(encode(out), "PRIVATE") {
			t.Fatalf("проекция %+v", out)
		}
		if op == "tasks.count" && *out.Items[0].Count != 1 {
			t.Fatal("чужая задача")
		}
		fedCheck(t, b.DropGrant(gid))
		if _, e = b.Result(q.ID); e == nil {
			t.Fatal("отозванный результат")
		}
	}
}
func TestFederationApprovalAndCrash(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	q := req(t, a, g, "tasks.create")
	q.Query = "задача"
	grant(t, b, id, "in", q, "allow")
	out, e := b.Accept(ctx, id, q)
	fedCheck(t, e)
	if out.Status != "awaiting_confirmation" {
		t.Fatal(out)
	}
	if b.Approve(q.ID, "bad", true) == nil {
		t.Fatal("подмена")
	}
	digest := hash([]byte(encode(q)))
	details, e := b.ApprovalDetails(q.ID, digest)
	fedCheck(t, e)
	if details.Query != q.Query {
		t.Fatal("детали согласия")
	}
	fedCheck(t, b.Approve(q.ID, digest, true))
	if _, e = b.ApprovalDetails(q.ID, digest); e == nil {
		t.Fatal("повтор деталей")
	}
	if b.Approve(q.ID, digest, true) == nil {
		t.Fatal("повтор согласия")
	}
	fedCheck(t, b.Run(ctx, q.ID))
	_, e = b.Accept(ctx, id, q)
	fedCheck(t, e)
	fedCheck(t, b.Run(ctx, q.ID))
	var n int
	fedCheck(t, b.s.db.QueryRow("SELECT COUNT(*) FROM tasks WHERE ref=?", q.ID).Scan(&n))
	if n != 1 {
		t.Fatal(n)
	}
	_, e = b.s.db.Exec("UPDATE federation_requests SET status='running' WHERE id=?", q.ID)
	fedCheck(t, e)
	fresh := b.s.newFedForTest()
	fedCheck(t, fresh.Run(ctx, q.ID))
	j, _, e := fresh.job(q.ID)
	fedCheck(t, e)
	if j.Status != "reconciliation_required" {
		t.Fatal(j)
	}
	fedCheck(t, fresh.Reconcile(q.ID))
	q.Query = "другая"
	if _, e = b.Accept(ctx, id, q); e == nil {
		t.Fatal("подмена")
	}
}
