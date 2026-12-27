package vaultv3

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func archive(t *testing.T, base string) *Archive {
	t.Helper()
	a, e := NewArchive(filepath.Join(base, "copies"), filepath.Join(base, "trust"), "test")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

type editor bool

func (g editor) MayChange(Prompt) bool { return bool(g) }
func (g editor) Confirm(Prompt) bool   { return bool(g) }
func (g editor) Audit(Action, bool)    {}
func TestArchive(t *testing.T) {
	base := t.TempDir()
	a := archive(t, base)
	pass := []byte("synthetic")
	var key []byte
	save := func(b []byte) bool { key = bytes.Clone(b); return true }
	if a.Initialize(pass, []Record{{"code", RecoveryCode, 1, []byte("one-use")}}, save) != nil {
		t.Fatal("init")
	}
	first, r, e := a.Backup()
	if e != nil || bytes.Contains(first, []byte("one-use")) {
		t.Fatal("backup")
	}
	row := Record{ID: "code", Version: 1}
	if _, e = a.EditRecord("user", pass, r, row, Redeem, editor(false)); e == nil {
		t.Fatal("denied")
	}
	var wg sync.WaitGroup
	var n atomic.Int32
	for range 2 {
		wg.Go(func() {
			v, e := a.EditRecord("user", pass, r, row, Redeem, editor(true))
			if e == nil && string(v) == "one-use" {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatal("duplicate", n.Load())
	}
	b, r2, e := a.Backup()
	if e != nil || r2.Generation != 2 {
		t.Fatal("edit")
	}
	if _, e = a.EditRecord("user", pass, r2, row, Redeem, editor(true)); e == nil {
		t.Fatal("replay")
	}
	if e = os.WriteFile(a.path(r2), first, 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.Backup(); e == nil {
		t.Fatal("rollback")
	}
	dst := archive(t, t.TempDir())
	if dst.Restore(r2, first, key, pass, save) == nil {
		t.Fatal("old")
	}
	if dst.Restore(r2, b, key, pass, save) != nil {
		t.Fatal("restore")
	}
	var l Lifecycle
	s, e := l.Open(dst, pass, time.Minute)
	if e != nil {
		t.Fatal("unlock")
	}
	if _, e = l.Open(dst, pass, time.Minute); e != nil || s.id != "" {
		t.Fatal("switch")
	}
	l.Lock()
}
func TestTransferReplay(t *testing.T) {
	base := t.TempDir()
	a := archive(t, base)
	p := []byte("demo")
	var recovery []byte
	if a.Initialize(p, nil, func(k []byte) bool { recovery = bytes.Clone(k); return true }) != nil {
		t.Fatal("init")
	}
	pub, key, _ := mldsa87.GenerateKey(rand.Reader)
	to, _ := hpke.MLKEM1024().GenerateKey()
	packet, e := Share("test", []Record{{"r", RecoveryCode, 1, []byte("fixture")}}, key, to.PublicKey(), func(Transfer) bool { return true })
	if e != nil {
		t.Fatal(e)
	}
	receive := func() error {
		r, _ := a.Head()
		return a.Import(p, r, packet, pub, to, func(Transfer) bool { return true })
	}
	if receive() != nil {
		t.Fatal("receive")
	}
	r, _ := a.Head()
	if _, e = a.EditRecord("user", p, r, Record{ID: "r", Version: 1}, Redeem, editor(true)); e != nil {
		t.Fatal(e)
	}
	backup, receipt, e := a.Backup()
	if e != nil {
		t.Fatal(e)
	}
	a.Close()
	a = archive(t, base)
	if receive() == nil {
		t.Fatal("replay")
	}
	a = archive(t, t.TempDir())
	if a.Restore(receipt, backup, recovery, p, func([]byte) bool { return true }) != nil || receive() == nil {
		t.Fatal("restore replay")
	}
}
func TestStaleSession(t *testing.T) {
	a := archive(t, t.TempDir())
	p := []byte("demo")
	if a.Initialize(p, []Record{{"note", Note, 1, []byte("old")}}, func([]byte) bool { return true }) != nil {
		t.Fatal("init")
	}
	var l Lifecycle
	defer l.Lock()
	s, e := l.Open(a, p, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	r, _ := a.Head()
	if _, e = a.EditRecord("user", p, r, Record{"note", Note, 1, []byte("new")}, Edit, editor(true)); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.describe(Request{View, "desk", "note"}, "user"); ok || s.id != "" {
		t.Fatal("stale")
	}
}
