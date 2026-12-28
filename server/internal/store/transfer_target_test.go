package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
	"github.com/google/uuid"
)

func TestTransferRollbackRequiresOriginalOwner(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "sema.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// Public issuance permits a single owner. Use the same credential issuer
	// to exercise ownership of transfers when two active owner credentials exist.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	firstKey, err := issueWorkspace(tx, WorkspaceGrant{Account: "owner", Role: workspace.Owner})
	if err != nil {
		t.Fatal(err)
	}
	secondKey, err := issueWorkspace(tx, WorkspaceGrant{Account: "other-owner", Role: workspace.Owner})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	owner, ok := s.TokenByValue(firstKey)
	if !ok {
		t.Fatal("первый владелец не прошёл аутентификацию")
	}
	other, ok := s.TokenByValue(secondKey)
	if !ok {
		t.Fatal("второй владелец не прошёл аутентификацию")
	}
	m, err := s.WorkspaceSelf(owner)
	if err != nil || m.Role != workspace.Owner {
		t.Fatalf("первый владелец не прошёл проверку прав: %+v, %v", m, err)
	}
	second, err := s.WorkspaceSelf(other)
	if err != nil || second.Role != workspace.Owner || second.Workspace != m.Workspace || owner.ID == other.ID {
		t.Fatalf("второй владелец не прошёл проверку прав: %+v, %v", second, err)
	}
	intent, err := s.CreateTransferIntent(owner, m.Workspace, "ws_transferFixture", []string{"tasks"})
	if err != nil {
		t.Fatal(err)
	}
	bundle := TransferBundle{
		TransferIdentity: intent.TransferIdentity,
		TransferVersion:  TransferVersion{Revision: uuid.NewString()},
		Sections:         intent.Sections,
		Tasks:            []TransferTask{{SourceID: "fixture-task", Title: "Задача переноса"}},
	}
	bundle.Digest = bundle.digest()
	if _, err := s.ConfirmTransfer(owner, m.Workspace, intent.ID, bundle.TransferVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyTransfer(owner, m.Workspace, intent.ID, bundle, func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RollbackTransfer(other, m.Workspace, intent.ID); !errors.Is(err, ErrWorkspaceAccess) {
		t.Fatalf("второй владелец смог выполнить откат: %v", err)
	}
	if tasks, err := s.PersonalTasks(false); err != nil || len(tasks) != 1 {
		t.Fatalf("попытка чужого отката изменила данные: %+v, %v", tasks, err)
	}
	for range 2 {
		if receipt, err := s.RollbackTransfer(owner, m.Workspace, intent.ID); err != nil || receipt.State != "rolled_back" {
			t.Fatalf("откат владельца не подтверждён: %+v, %v", receipt, err)
		}
	}
	if _, err := s.RollbackTransfer(other, m.Workspace, intent.ID); !errors.Is(err, ErrWorkspaceAccess) {
		t.Fatalf("второй владелец получил квитанцию отката: %v", err)
	}
	if tasks, err := s.PersonalTasks(false); err != nil || len(tasks) != 0 {
		t.Fatalf("откат оставил импортированную задачу: %+v, %v", tasks, err)
	}
}
