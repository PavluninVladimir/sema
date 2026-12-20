package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func TestWorkspaceOwnerFile(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "sema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	taken := filepath.Join(dir, "taken")
	if err = os.WriteFile(taken, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = initWorkspaceOwner(st, taken); err == nil {
		t.Fatal("перезапись файла")
	}
	if data, err := os.ReadFile(taken); err != nil || string(data) != "existing" {
		t.Fatal("потерян файл")
	}
	path := filepath.Join(dir, "new")
	if err = initWorkspaceOwner(st, path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("не закрыты права файла")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tok, ok := st.TokenByValue(strings.TrimSpace(string(data)))
	if !ok {
		t.Fatal("записан неверный ключ")
	}
	if m, err := st.WorkspaceSelf(tok); err != nil || m.Role != workspace.Owner {
		t.Fatal("нет владельца", err)
	}
	next := filepath.Join(dir, "another")
	if err = initWorkspaceOwner(st, next); err == nil {
		t.Fatal("выданы права второму владельцу")
	}
	if _, err = os.Stat(next); !os.IsNotExist(err) {
		t.Fatal("остался лишний ключ")
	}
}
