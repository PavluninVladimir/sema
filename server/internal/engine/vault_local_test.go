package engine

import (
	"bytes"
	"context"
	"github.com/PavluninVladimir/sema/server/internal/store"
	v "github.com/PavluninVladimir/sema/server/internal/vaultv3"
	"testing"
	"time"
)

func TestVaultLocal(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	h := store.Host{Name: "fixture", Addr: "127.0.0.1", Port: 22, User: "test", Kind: store.HostLinux, Key: "ssh:fixture", Fingerprint: "SHA256:fixture"}
	if err := st.SaveHost(&h); err != nil {
		t.Fatal(err)
	}
	addRules(t, st, h.Name, store.RuleAsk, "systemctl --user restart test.service")
	pass := []byte("synthetic")
	data, _ := v.Pack([]v.Record{{ID: "id", Kind: v.Password, Version: 1, Value: []byte("synthetic-marker")}})
	blob, a, k, err := v.Create("s", pass, data)
	clear(k)
	if err != nil {
		t.Fatal(err)
	}
	s, err := v.Unlock("s", a, blob, pass, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Lock()
	calls, asks := 0, 0
	g := vaultLocal{engine: e, binding: vaultBinding{"fixture", "127.0.0.1:22", "test", "SHA256:fixture", "test.service", "s", "owner", "id", 1}}
	g.confirm = func(context.Context, v.Prompt, vaultBinding) bool { asks++; return true }
	g.handoff = func(_ context.Context, b vaultBinding, val []byte) bool {
		calls++
		return b.Unit == "test.service" && bytes.Equal(val, []byte("synthetic-marker"))
	}
	if err = g.run(context.Background(), s); err != nil || calls != 1 {
		t.Fatal("valid", err, asks, calls)
	}
	g.confirm = func(context.Context, v.Prompt, vaultBinding) bool {
		asks++
		h.NoSudo = true
		if err := st.SaveHost(&h); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if g.run(context.Background(), s) == nil || g.run(context.Background(), s) == nil || calls != 1 || asks != 2 {
		t.Fatal("policy")
	}
	logs, err := st.SecretLog("vault-v3", 10)
	if err != nil || len(logs) != 3 {
		t.Fatal("audit", err, len(logs))
	}
	for _, row := range logs {
		if row.Note != "restart-service" || row.Who != "Сёма на Mac" {
			t.Fatal("unsafe log")
		}
	}
}
