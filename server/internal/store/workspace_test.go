package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func TestWorkspaceRestartExpiryAndStaleIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sema.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	var raw string
	if err = s.InitWorkspaceOwner(func(v string) error { raw = v; return nil }); err != nil {
		t.Fatal(err)
	}
	owner, ok := s.TokenByValue(raw)
	if !ok {
		t.Fatal("нет владельца")
	}
	m, err := s.WorkspaceSelf(owner)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour)
	key, err := s.GrantWorkspace(owner, m.Workspace, WorkspaceGrant{Account: "alex", Role: workspace.Reviewer, Expires: &until})
	if err != nil {
		t.Fatal(err)
	}
	user, ok := s.TokenByValue(key)
	if !ok {
		t.Fatal("нет участника")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.WorkspaceSelf(user)
	if err != nil || after.Workspace != m.Workspace || after.Account != "alex" || after.Role != workspace.Reviewer || after.Expires == nil || !after.Expires.Equal(until) {
		t.Fatal("изменилось членство после перезапуска", err)
	}
	if _, err = s.db.Exec("UPDATE workspace_members SET expires=? WHERE account='alex'", time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceSelf(user); err == nil {
		t.Fatal("действует истёкшее членство")
	}
	stale := *owner
	stale.Hash = HashSecret("wrong")
	if _, err = s.WorkspaceSelf(&stale); err == nil {
		t.Fatal("доверились совпадению локальных номеров ключей")
	}
	if _, err = s.GrantWorkspace(owner, m.Workspace, WorkspaceGrant{Account: "alex", Role: workspace.Admin}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceSelf(user); err == nil {
		t.Fatal("повторная выдача оживила старый пропуск")
	}
	if err = s.RevokeToken(owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceSelf(owner); err == nil {
		t.Fatal("не учтён отзыв обычным механизмом")
	}
	if err = s.InitWorkspaceOwner(func(v string) error { return nil }); err != nil {
		t.Fatal("восстановить владельца", err)
	}
}
