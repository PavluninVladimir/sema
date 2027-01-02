package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestModelControlRoundTrip(t *testing.T) {
	local, remote := &fakeProvider{answer: "local"}, &fakeProvider{answer: "remote"}
	d, ds := newTestEngine(t, "test-model", local)
	h, hs := newTestEngine(t, "test-model", remote)
	for _, e := range []*Engine{d, h} {
		if err := e.saveUserModels([]ModelConf{{Name: "test-model", Type: "openai", BaseURL: "https://api.openai.com/v1", Model: "test-model"}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	drop := ""
	d.modelControl.request = func(ctx context.Context, peer, op string, data []byte) ([]byte, error) {
		if drop == "offline" {
			return nil, errModelOffline
		}
		if peer != "server" {
			t.Fatal(peer)
		}
		out, err := h.handleModelControl(ctx, "desktop", op, data)
		if drop == op {
			return nil, errModelOffline
		}
		return out, err
	}
	h.modelControl.request = d.modelControl.request
	act := func(e *Engine, action, peer string) {
		t.Helper()
		if err := e.ChangeModelControl(ctx, action, peer); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	if d.ChangeModelControl(ctx, "preview", "server") == nil {
		t.Fatal("unapproved preview")
	}
	act(h, "grant_keys", "desktop")
	act(d, "preview", "server")
	act(h, "cancel", "desktop")
	act(h, "grant_keys", "desktop")
	if d.ChangeModelControl(ctx, "claim_keys", "server") == nil || d.lease().Mode != "preview" {
		t.Fatal("stale key grant")
	}
	act(d, "cancel", "server")
	act(h, "cancel", "desktop")
	act(h, "grant", "desktop")
	act(d, "preview", "server")
	if d.ChangeModelControl(ctx, "claim_keys", "") == nil {
		t.Fatal("unexpected key grant")
	}
	drop = "claim"
	if d.ChangeModelControl(ctx, "claim", "") == nil || !d.modelRemote() || h.lease().Mode != "host" {
		t.Fatalf("claim recovery %s %s", d.lease().Mode, h.lease().Mode)
	}
	drop = ""
	act(d, "retry", "")
	if d.lease().Mode != "remote" {
		t.Fatal(d.lease().Mode)
	}
	if restored := (&Engine{store: ds}).lease(); restored.Mode != "remote" {
		t.Fatal(restored.Mode)
	}
	if err := ds.SetSetting(modelRoleRestKey, "17"); err != nil {
		t.Fatal(err)
	}
	drop = "sync"
	if d.ChangeModelControl(ctx, "sync", "") == nil {
		t.Fatal("expected lost sync ack")
	}
	drop = ""
	act(d, "sync", "")
	if hs.Setting(modelRoleRestKey, "") != "17" {
		t.Fatal("desktop edit not replicated")
	}
	if err := hs.SetSetting(modelRoleRestKey, "18"); err != nil {
		t.Fatal(err)
	}
	act(d, "sync", "")
	if ds.Setting(modelRoleRestKey, "") != "18" {
		t.Fatal("server edit not replicated")
	}
	data, _ := json.Marshal(modelInvocation{Kind: "text", Model: "test-model", Prompt: "Ready?", Class: store.ClassPlain, Consumer: "chat:1"})
	h.setProvider("test-model", remote)
	d.setProvider("test-model", local)
	raw, err := d.modelRPC(ctx, "invoke", data)
	if err != nil || remote.calls != 1 || local.calls != 0 {
		t.Fatalf("invoke %s %v %d %d", raw, err, remote.calls, local.calls)
	}
	p := d.provider("test-model")
	if got, err := p.Complete(ctx, "Hello"); err != nil || got != "remote" || remote.calls != 2 || local.calls != 0 {
		t.Fatalf("provider: %s %v", got, err)
	}
	drop = "offline"
	if _, err := p.Complete(ctx, "Offline"); err == nil || local.calls != 0 {
		t.Fatal("provider fallback")
	}
	if _, err = d.modelRPC(ctx, "invoke", data); err == nil || !d.modelRemote() || local.calls != 0 {
		t.Fatal("offline fallback")
	}
	drop = "release"
	if d.ChangeModelControl(ctx, "return", "") == nil || !d.modelRemote() {
		t.Fatal("lost release ack")
	}
	drop = ""
	act(d, "retry", "")
	if d.modelRemote() || h.lease().Mode != "local" {
		t.Fatal("not released")
	}
	act(h, "grant", "desktop")
	act(d, "preview", "server")
	act(d, "claim", "")
	_ = ds.SetSetting(modelRoleRestKey, "22")
	_ = hs.SetSetting(modelRoleRestKey, "23")
	if d.ChangeModelControl(ctx, "sync", "") != errModelConflict || hs.Setting(modelRoleRestKey, "") != "23" {
		t.Fatal("conflicting changes overwritten")
	}
	act(d, "release_conflict", "server")
	if d.modelRemote() || ds.Setting(modelRoleRestKey, "") != "22" || hs.Setting(modelRoleRestKey, "") != "23" {
		t.Fatal("conflict release")
	}
}

// Exercise the real signed envelope and both application handlers. Only the
// agent's network hop and the external provider are replaced in this test.
func pairedControlEngines(t *testing.T) (*Engine, *Engine, store.FedNode, store.FedNode) {
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setup := func() (*Engine, store.FedNode) {
		t.Helper()
		e, s := newTestEngine(t, "test-model", &fakeProvider{})
		check(e.saveUserModels([]ModelConf{{Name: "test-model", Type: "openai", BaseURL: "https://api.openai.com/v1", Model: "test-model"}}))
		check(s.SaveSecret(&store.Secret{Name: "agents:root-cert", Kind: store.SecretOther}, rand.Text()))
		check(s.SaveAgent(&store.Agent{Name: "relay", State: store.AgentOK, Fingerprint: "local", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
		f := e.Federation()
		f.Enabled = func() bool { return true }
		f.Online = func(string) bool { return true }
		n, err := f.Identity()
		check(err)
		return e, n
	}
	d, desktop := setup()
	h, server := setup()
	a, b := d.Federation(), h.Federation()
	a.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
		return b.Receive(c, "relay", p)
	}
	b.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
		return a.Receive(c, "relay", p)
	}
	group, err := a.NewGroup("models")
	check(err)
	code, err := a.Invite("relay", group, time.Minute)
	check(err)
	_, err = b.Join(ctx, "relay", code)
	check(err)
	check(a.Confirm(ctx, server.ID, server.Fingerprint()))
	check(b.Confirm(ctx, desktop.ID, desktop.Fingerprint()))
	return d, h, desktop, server
}
func TestModelControlPairedEngines(t *testing.T) {
	ctx := context.Background()
	d, h, desktop, server := pairedControlEngines(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(h.ChangeModelControl(ctx, "grant", desktop.ID))
	check(d.ChangeModelControl(ctx, "preview", server.ID))
	if len(d.ModelControl().Preview) == 0 {
		t.Fatal("empty preview")
	}
	if d.ChangeModelControl(ctx, "claim", "wrong") == nil {
		t.Fatal("stale confirmation")
	}
	check(d.ChangeModelControl(ctx, "claim", server.ID))
	h.setProvider("test-model", &fakeProvider{answer: "on server"})
	got, err := d.provider("test-model").Complete(ctx, "Hello")
	check(err)
	if got != "on server" {
		t.Fatal("wrong execution site")
	}
	check(d.ChangeModelControl(ctx, "return", server.ID))
}
