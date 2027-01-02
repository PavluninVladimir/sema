package managedcode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const purgeTestPeer = "00000000-0000-4000-8000-000000000001"
const otherPurgeTestPeer = "00000000-0000-4000-8000-000000000002"

func openPurgeFixture(t *testing.T, dataDir, peer string) *Store {
	t.Helper()
	s, err := OpenManaged(dataDir, peer, digest([]byte(peer)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func commitPurgeFixture(t *testing.T, s *Store, base string, m Manifest) Result {
	t.Helper()
	result, err := s.Commit(base, m)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPurgeVerifiedPairPreservesSourceAndOtherPair(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	desk := filepath.Join(base, "desk")
	writeFixture(t, root, "code.go", "package work")
	runGit(t, root, "init", "-q")
	settings, _ := json.Marshal(deskBindings{Projects: []string{root}})
	writeFixture(t, desk, "desk.json", string(settings))
	source := openPurgeFixture(t, desk, purgeTestPeer)
	defer func() {
		got, err := os.ReadFile(filepath.Join(root, "code.go"))
		if err != nil || string(got) != "package work" {
			t.Fatalf("working tree modified by purge")
		}
	}()
	m, err := source.Scan(context.Background(), desk, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	commitPurgeFixture(t, source, "", m)
	server := t.TempDir()
	receiver := openPurgeFixture(t, server, purgeTestPeer)
	other := openPurgeFixture(t, server, otherPurgeTestPeer)
	for _, s := range []*Store{receiver, other} {
		copyChunks(t, source, s, m)
		commitPurgeFixture(t, s, "", m)
	}
	if _, err := receiver.Materialize(m.Revision, m.Repositories[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := receiver.VerifyPurge(m.Revision); err != nil {
		t.Fatal(err)
	}
	if err := receiver.Purge(digest([]byte("wrong"))); !errors.Is(err, ErrPurgeConflict) {
		t.Fatalf("wrong revision: %v", err)
	}
	if err := receiver.Purge(m.Revision); err != nil {
		t.Fatal(err)
	}
	receiver = openPurgeFixture(t, server, purgeTestPeer)
	if err := receiver.VerifyPurge(m.Revision); err != nil {
		t.Fatalf("receipt lost after reopening: %v", err)
	}
	if err := receiver.Purge(m.Revision); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	for _, name := range append(managedDirectories[:], "head") {
		if _, err := os.Lstat(filepath.Join(receiver.dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retained data at %s: %v", name, err)
		}
	}
	for _, s := range []*Store{source, other} {
		if got, err := s.ReadLocal(root, "code.go"); err != nil || string(got) != "package work" {
			t.Fatalf("other copy removed: %v", err)
		}
	}
	if err := receiver.WriteChunk(digest([]byte("late")), []byte("late")); !errors.Is(err, errManagedClosed) {
		t.Fatalf("late upload outcome: %v", err)
	}
	if _, err := receiver.Commit("", Manifest{}); !errors.Is(err, errManagedClosed) {
		t.Fatalf("late commit outcome: %v", err)
	}
	if err := receiver.ResetAfterPurge(); err != nil {
		t.Fatal(err)
	}
	copyChunks(t, source, receiver, m)
	commitPurgeFixture(t, receiver, "", m)
}

func TestPurgeRejectsConflictAndSubstitutedPaths(t *testing.T) {
	dataDir := t.TempDir()
	s := openPurgeFixture(t, dataDir, purgeTestPeer)
	head := commitPurgeFixture(t, s, "", Manifest{})
	repo := Repository{ID: digest([]byte("demo")), Name: "demo"}
	graph, _ := json.Marshal(newGraph(repo.Name).finish())
	var err error
	repo.Graph, err = s.capture("graph.json", graph)
	if err != nil {
		t.Fatal(err)
	}
	if conflict := commitPurgeFixture(t, s, "", Manifest{Repositories: []Repository{repo}}); !conflict.Conflict {
		t.Fatal("expected conflicting version")
	}
	if err := s.VerifyPurge(head.Revision); !errors.Is(err, ErrPurgeConflict) {
		t.Fatalf("expected verification conflict: %v", err)
	}
	if err := s.Purge(head.Revision); !errors.Is(err, ErrPurgeConflict) {
		t.Fatalf("expected purge conflict: %v", err)
	}
	if _, err := s.Revision(head.Revision); err != nil {
		t.Fatalf("purge removed conflicted head: %v", err)
	}
	outside := t.TempDir()
	writeFixture(t, outside, "chunks/precious", "private")
	writeFixture(t, outside, "conflicts/.keep", "private")
	original := s.dir + "-original"
	if err := os.Rename(s.dir, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, s.dir); err != nil {
		t.Fatal(err)
	}
	if err := s.Purge(""); err == nil {
		t.Fatal("purged substituted pair directory")
	}
	if _, err := OpenManaged(dataDir, purgeTestPeer, digest([]byte(purgeTestPeer))); err == nil {
		t.Fatal("opened substituted pair directory")
	}
	if data, err := os.ReadFile(filepath.Join(outside, "chunks", "precious")); err != nil || string(data) != "private" {
		t.Fatalf("outside path affected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(original, "head")); err != nil {
		t.Fatalf("original head affected: %v", err)
	}
}

func TestPurgeRecoversAfterInterruptedCleanup(t *testing.T) {
	dataDir := t.TempDir()
	s := openPurgeFixture(t, dataDir, purgeTestPeer)
	head := commitPurgeFixture(t, s, "", Manifest{})
	root, err := s.purgeRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := writePurgeMarker(root, head.Revision); err != nil {
		t.Fatal(err)
	}
	if err := root.Remove("head"); err != nil {
		t.Fatal(err)
	}
	root.Close()
	s = openPurgeFixture(t, dataDir, purgeTestPeer)
	if err := s.ResetAfterPurge(); !errors.Is(err, errManagedClosed) {
		t.Fatalf("reopened unfinished cleanup: %v", err)
	}
	if err := s.VerifyPurge(""); !errors.Is(err, ErrPurgeConflict) {
		t.Fatalf("resumed with wrong receipt: %v", err)
	}
	if err := s.Purge(head.Revision); err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if _, err := s.Revision(head.Revision); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retained previous revision: %v", err)
	}
}

func TestPurgeAndCommitSerialize(t *testing.T) {
	s := openPurgeFixture(t, t.TempDir(), purgeTestPeer)
	head := commitPurgeFixture(t, s, "", Manifest{})
	repo := Repository{ID: digest([]byte("demo")), Name: "demo"}
	graph, _ := json.Marshal(newGraph(repo.Name).finish())
	var err error
	repo.Graph, err = s.capture("graph.json", graph)
	if err != nil {
		t.Fatal(err)
	}
	next := Manifest{Repositories: []Repository{repo}}
	start := make(chan struct{})
	committed := make(chan error, 1)
	go func() {
		<-start
		_, err := s.Commit(head.Revision, next)
		committed <- err
	}()
	close(start)
	purgeErr := s.Purge(head.Revision)
	commitErr := <-committed
	switch {
	case purgeErr == nil && errors.Is(commitErr, errManagedClosed):
	case commitErr == nil && errors.Is(purgeErr, ErrPurgeConflict):
	default:
		t.Fatalf("race outcomes: purge %v, commit %v", purgeErr, commitErr)
	}
}
