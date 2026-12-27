package vaultv3_test

import (
	"bytes"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	v "github.com/PavluninVladimir/sema/server/internal/vaultv3"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrateCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")
	s, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	box, e := secret.New("synthetic-test-owner-key-0123456789")
	if e != nil {
		t.Fatal(e)
	}
	s.UseSecretBox(box)
	if e = s.SaveSecret(&store.Secret{Name: "fixture", Kind: store.SecretPassword, CreatedBy: store.SecretByHuman}, "synthetic-value"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	copyPath := filepath.Join(dir, "copy.db")
	if e = os.WriteFile(copyPath, before, 0600); e != nil {
		t.Fatal(e)
	}
	a, e := v.NewArchive(filepath.Join(dir, "data"), filepath.Join(dir, "anchors"), "demo")
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	selected := map[string]string{"fixture": "id"}
	pw := []byte("synthetic")
	if a.MigrateCopy(copyPath, box, selected, pw, func([]byte) bool { return false }) == nil {
		t.Fatal("cancel")
	}
	if _, e = a.Head(); e == nil {
		t.Fatal("published")
	}
	if e = a.MigrateCopy(copyPath, box, selected, pw, func([]byte) bool { return true }); e != nil {
		t.Fatal(e)
	}
	var l v.Lifecycle
	if _, e = l.Open(a, pw, time.Minute); e != nil {
		t.Fatal(e)
	}
	l.Lock()
	after, e := os.ReadFile(copyPath)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("modified")
	}
	old, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	old.UseSecretBox(box)
	if v, ok := old.SecretValue("fixture"); !ok || v != "synthetic-value" {
		t.Fatal("rollback")
	}
}
