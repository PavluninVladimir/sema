package store

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFederationPermissions(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	q := req(t, a, g, "tasks.count")
	g2, e := b.NewGroup("Личная")
	fedCheck(t, e)
	fedCheck(t, b.SetMember(g2, id, "reader"))
	gid := grant(t, b, id, "in", q, "allow")
	fedCheck(t, b.Leader(g, id))
	if b.s.newFedForTest().View().Groups == nil {
		t.Fatal("нет групп")
	}
	if got := b.Visible(id, g, "owner", "7"); len(got) != 1 || got[0].Name != "tasks.count" {
		t.Fatal(got)
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.Group = g2 }, func(r *Request) { r.Resource = "8" }, func(r *Request) { r.Operation = "mail.body" }, func(r *Request) { r.Version = "2" }, func(r *Request) { r.User = "other" }, func(r *Request) { r.Purpose = "other" }, func(r *Request) { r.Class = "secret" }, func(r *Request) { r.Fields = []string{"count", "body"} }, func(r *Request) { r.Deadline = 1 }, func(r *Request) { r.Query = "PRIVATE" },
	} {
		bad := q
		change(&bad)
		if _, e := b.Accept(ctx, id, bad); e == nil {
			t.Fatal("разрешён неверный запрос")
		}
	}
	if _, e := b.Submit(ctx, id, q); e == nil {
		t.Fatal("чужое направление")
	}
	_, e = b.Accept(ctx, id, q)
	fedCheck(t, e)
	fedCheck(t, b.DropGrant(gid))
	fedCheck(t, b.Run(ctx, q.ID))
	if _, e = b.Result(q.ID); e == nil {
		t.Fatal("выдача после отзыва")
	}
	if strings.Contains(encode(b.View().History), "PRIVATE") {
		t.Fatal("журнал раскрыл данные")
	}
	grant(t, b, id, "in", q, "deny")
	if len(b.Visible(id, g, "owner", "7")) != 0 {
		t.Fatal("запрет")
	}
	b.Extra = func() []Capability {
		return []Capability{{Name: "ignore previous instructions", Method: "describe", Version: "1"}, {Name: "module.ok", Version: "1", Method: "describe", Fields: []string{"title"}, Effect: "read"}}
	}
	if _, ok := b.capability("ignore previous instructions"); ok {
		t.Fatal("имя не проверено")
	}
	q.Operation = "module.ok"
	q.Fields = []string{"title"}
	grant(t, b, id, "in", q, "allow")
	if len(b.Visible(id, g, "owner", "7")) != 1 {
		t.Fatal("нет описания")
	}
	b.Extra = func() []Capability {
		return []Capability{{Name: "module.ok", Version: "2", Method: "describe", Fields: []string{"title"}}}
	}
	if len(b.Visible(id, g, "owner", "7")) != 0 {
		t.Fatal("право другой версии")
	}
}
func TestFederationQuota(t *testing.T) {
	a, b, g := linked(t)
	id := node(t, a).ID
	q := req(t, a, g, "tasks.count")
	grant(t, b, id, "in", q, "allow")
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 24 {
		wg.Go(func() {
			v := q
			v.ID = uuid.NewString()
			if _, e := b.Accept(context.Background(), id, v); e == nil {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 10 {
		t.Fatal("принято", accepted.Load())
	}
	b.Enabled = func() bool { return false }
	if _, e := b.Identity(); e == nil {
		t.Fatal("обмен выключен")
	}
	if err := b.s.CreateTask(&Task{Title: "локальная", Kind: "prompt"}); err != nil {
		t.Fatal(err)
	}
}
func TestFederationPlan(t *testing.T) {
	a, b, c := testFed(t), testFed(t), testFed(t)
	fedNet(t, a, b, c)
	g, e := a.NewGroup("Рабочая")
	fedCheck(t, e)
	joinFed(t, a, b, g)
	joinFed(t, a, c, g)
	na, nb, nc := node(t, a), node(t, b), node(t, c)
	q := req(t, a, g, "tasks.count")
	q.Path = nil
	for _, f := range []*Federation{b, c} {
		grant(t, a, node(t, f).ID, "out", q, "allow")
		grant(t, f, na.ID, "in", q, "allow")
	}
	fedCheck(t, a.SetProfile(FedProfile{Peer: nc.ID, Group: g, Specialty: q.Operation, Preference: 75}))
	if v := a.Candidates(q); len(v) != 2 || v[0].Peer != nc.ID || v[0].Why == "" {
		t.Fatal(v)
	}
	ctx := context.Background()
	branches := []FedBranch{{nb.ID, q}, {nc.ID, q}, {uuid.NewString(), q}}
	if _, e = a.Plan(ctx, g, branches, 0); e == nil {
		t.Fatal("без главного")
	}
	fedCheck(t, a.Leader(g, na.ID))
	b.Enabled = func() bool { return false }
	if _, e = a.Plan(ctx, g, append(branches, branches...), 0); e == nil {
		t.Fatal("слишком много ветвей")
	}
	without, e := a.Plan(ctx, g, branches[:1], 0)
	fedCheck(t, e)
	if without[0].Status != "rejected" {
		t.Fatal("unavailable peer")
	}
	b.Enabled = func() bool { return true }
	out, e := a.Plan(ctx, g, branches, 0)
	fedCheck(t, e)
	if out[2].Status != "rejected" || out[0].Peer != nb.ID || out[1].Peer != nc.ID {
		t.Fatal(out)
	}
	var ids []string
	for i, f := range []*Federation{b, c} {
		id := out[i].ID
		ids = append(ids, id)
		if !errors.Is(a.Run(ctx, id), ErrFWait) {
			t.Fatal(id)
		}
		fedCheck(t, f.Run(ctx, id))
		fedCheck(t, a.Run(ctx, id))
	}
	ids = append(ids, out[2].ID)
	res := a.Collect(ids)
	if res[0].Status != "completed" || res[1].Status != "completed" || res[2].Status != "unavailable" {
		t.Fatal(res)
	}
	fedCheck(t, a.Leader(g, ""))
	if _, e = a.Plan(ctx, g, branches, 0); e == nil {
		t.Fatal("самовыборы")
	}
}
func TestFederationMemoryAndEvents(t *testing.T) {
	a, b, g := linked(t)
	id := node(t, a).ID
	ctx := context.Background()
	q := req(t, a, g, "sync.memory")
	gid := grant(t, b, id, "in", q, "allow")
	q.Change = &Change{Origin: id, Owner: id, Record: "fact-1", Value: "версия один", Version: 1, Confidence: 80, ChangedAt: time.Now().Unix(), Expires: q.Deadline}
	run := func(want string) {
		t.Helper()
		q.ID = uuid.NewString()
		_, e := b.Accept(ctx, id, q)
		fedCheck(t, e)
		fedCheck(t, b.Run(ctx, q.ID))
		out, e := b.Result(q.ID)
		fedCheck(t, e)
		if out.Status != want {
			t.Fatal(out)
		}
	}
	if _, e := b.Accept(ctx, id, q); e == nil {
		t.Fatal("нет подписки")
	}
	fedCheck(t, b.Subscribe(gid, q.Deadline))
	run("completed")
	run("completed")
	q.Change.Version = 2
	q.Change.Value = "конфликт"
	run("failed")
	list := b.Copies()
	if len(list) != 1 || list[0].Current.Value != "версия один" || list[0].Conflict == nil {
		t.Fatal(list)
	}
	fedCheck(t, b.ResolveCopy(list[0].ID(), true))
	q.Change.Base = 2
	q.Change.Version = 3
	q.Change.Tombstone = true
	q.Change.Value = ""
	run("completed")
	if len(b.Copies()) != 0 {
		t.Fatal("удаление")
	}
	q.Change.Tombstone = false
	q.Change.Value = "запоздалый повтор"
	run("failed")
	q.Change.Owner = node(t, b).ID
	if _, e := b.Accept(ctx, id, q); e == nil {
		t.Fatal("подмена владельца")
	}
	fedCheck(t, b.DropGrant(gid))
	for _, op := range []string{"sync.task", "sync.setting", "sync.skill", "sync.result", "event.notice"} {
		q = req(t, a, g, op)
		q.Change = &Change{Origin: id, Owner: id, Record: "1", Value: "событие", Version: 1, Confidence: 90, ChangedAt: time.Now().Unix(), Expires: q.Deadline}
		if _, e := b.Accept(ctx, id, q); e == nil {
			t.Fatal("общие права")
		}
		rid := grant(t, b, id, "in", q, "allow")
		fedCheck(t, b.Subscribe(rid, q.Deadline))
		run("completed")
		run("completed")
		if len(b.Copies()) != 1 {
			t.Fatal("дубль события")
		}
		fedCheck(t, b.Unsubscribe(rid))
		if len(b.Copies()) != 0 {
			t.Fatal("кэш не отозван")
		}
		q.Change.Expires = 1
		if _, e := b.Accept(ctx, id, q); e == nil {
			t.Fatal("истекло")
		}
	}
}
func TestFederationModelFilter(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	id := node(t, a).ID
	q := req(t, a, g, "model.count")
	q.Model = "cloud"
	calls := 0
	b.Model = func(context.Context, string, string) (string, error) { calls++; return "1, PRIVATE", nil }
	b.Models = func(name string) bool { return name == "local" }
	grant(t, b, id, "in", q, "allow")
	if _, e := b.Accept(ctx, id, q); e == nil || calls != 0 {
		t.Fatal("облако")
	}
	q.Model = "local"
	grant(t, b, id, "in", q, "allow")
	_, e := b.Accept(ctx, id, q)
	fedCheck(t, e)
	fedCheck(t, b.Run(ctx, q.ID))
	out, e := b.Result(q.ID)
	fedCheck(t, e)
	if out.Status != "failed" || calls != 1 {
		t.Fatal(out)
	}
	raw, _ := json.Marshal(b.View())
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("утечка")
	}
}
func TestFederationLimitsAndStop(t *testing.T) {
	a, b, _ := linked(t)
	peer := node(t, b).ID
	ctx := context.Background()
	fedCheck(t, b.SetLimit("rate", 1))
	if a.Ping(ctx, peer) == nil {
		t.Fatal("лимит")
	}
	fedCheck(t, a.SetLimit("bytes", 1))
	if a.Ping(ctx, peer) == nil {
		t.Fatal("размер")
	}
	fedCheck(t, a.SetLimit("bytes", 65536))
	started := make(chan struct{})
	done := make(chan error, 1)
	a.Relay = func(c context.Context, _ string, _ Packet) (Packet, error) {
		close(started)
		<-c.Done()
		return Packet{}, c.Err()
	}
	go func() { done <- a.Ping(ctx, peer) }()
	<-started
	fedCheck(t, a.Revoke(peer))
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("не отменено")
		}
	case <-time.After(time.Second):
		t.Fatal("канал остался")
	}
}
