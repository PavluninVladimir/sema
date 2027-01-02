package managedcode

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeFixture(t *testing.T, dir, file, text string) {
	t.Helper()
	p := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	if out, err := git(context.Background(), root, args...); err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}

func TestSelectedSourceAndGraph(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "selected")
	unselected := filepath.Join(base, "unselected")
	desk := filepath.Join(base, "desk")
	writeFixture(t, base, "outside/secret", "outside file")
	writeFixture(t, repo, ".gitignore", "ignored\n")
	writeFixture(t, repo, "main.go", "package repo\nfunc Start() { finish() }\n")
	writeFixture(t, repo, "other.go", "package repo\nfunc finish() {}\n")
	writeFixture(t, repo, "ignored", "ignored file")
	writeFixture(t, repo, ".env.local", "API_TOKEN=private")
	writeFixture(t, repo, "dist/compiled.js", "build output")
	writeFixture(t, repo, "obscure.go", "package repo\n// -----BEGIN PRIVATE KEY-----\n")
	writeFixture(t, repo, "library.go", "package repo\nvar apiKey = \"github_pat_\" + \"ABC\"\n// ghp_012345678901234567890123456789012345\n")
	writeFixture(t, repo, "large", string(bytes.Repeat([]byte{'a'}, MaxChunkSize+1)))
	writeFixture(t, repo, "redirect/secret", "tracked replacement")
	writeFixture(t, unselected, "hidden.go", "package private")
	if err := os.Symlink(filepath.Join(base, "outside/secret"), filepath.Join(repo, "symlink")); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "main.go", "large", ".env.local", "dist", "redirect", "symlink")
	if err := os.RemoveAll(filepath.Join(repo, "redirect")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "outside"), filepath.Join(repo, "redirect")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(repo, "sub")
	payload, _ := json.Marshal(deskBindings{Projects: []string{unselected}, Links: map[string]string{
		repo: "tasks:personal@1", linked: "tasks:personal@2",
	}})
	writeFixture(t, desk, "desk.json", string(payload))
	labels, _ := json.Marshal(map[string]Label{repo: {Name: "Сёма", Order: 9}, linked: {Name: "Часть"}, unselected: {Name: "Частное"}})
	writeFixture(t, desk, "code-labels.json", string(labels))
	local, err := Open(filepath.Join(base, "local"))
	if err != nil {
		t.Fatal(err)
	}
	remote, err := Open(filepath.Join(base, "remote"))
	if err != nil {
		t.Fatal(err)
	}

	roots, err := BoundRoots(desk)
	if err != nil || !reflect.DeepEqual(roots, []string{repo, linked, unselected}) {
		t.Fatalf("roots %v, %v", roots, err)
	}
	if roots, err := AvailableRoots(desk); err != nil || !reflect.DeepEqual(roots, []string{repo}) {
		t.Fatalf("available Git roots %v, %v", roots, err)
	}
	if _, err := local.Scan(ctx, desk, []string{base}); err == nil {
		t.Fatal("scanned an unbound folder")
	}
	if empty, err := local.Scan(ctx, desk, nil); err != nil || len(empty.Repositories) != 0 {
		t.Fatalf("empty selection read repositories: %+v, %v", empty, err)
	}
	m, err := local.Scan(ctx, desk, []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Repositories) != 1 {
		t.Fatalf("repositories: %+v", m.Repositories)
	}
	project := m.Repositories[0]
	if project.Project != "tasks:personal@1" || project.Label.Name != "Сёма" || !validHash(project.ID) {
		t.Fatalf("metadata: %+v", project)
	}
	if len(project.Folders) != 1 || project.Folders["sub"].Label.Name != "Часть" || project.Folders["sub"].Project != "tasks:personal@2" {
		t.Fatalf("folder bindings %+v", project.Folders)
	}
	var files []string
	for _, file := range project.Files {
		files = append(files, file.Path)
		if file.Path == "large" && len(file.Chunks) != 2 {
			t.Fatalf("large file has %d chunks", len(file.Chunks))
		}
	}
	if want := []string{".gitignore", "large", "main.go", "other.go"}; !reflect.DeepEqual(files, want) {
		t.Fatalf("files %q, want %q", files, want)
	}
	if _, err := remote.Commit("", m); err == nil {
		t.Fatal("committed incomplete snapshot")
	}
	copyChunks(t, local, remote, m)
	result, err := remote.Commit("", m)
	if err != nil || result.Conflict || result.Current != m.Revision {
		t.Fatalf("commit %+v, %v", result, err)
	}
	copyDir, err := remote.Materialize(m.Revision, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	graphData, err := os.ReadFile(filepath.Join(copyDir, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	var graph codeGraph
	if err := json.Unmarshal(graphData, &graph); err != nil {
		t.Fatal(err)
	}
	for i, node := range graph.Nodes {
		if node.Name == "Start" && len(node.Out) == 1 && graph.Nodes[node.Out[0]].Name == "finish" {
			if i == node.Out[0] {
				t.Fatal("graph edge points to same symbol")
			}
			return
		}
	}
	t.Fatalf("missing graph edge: %+v", graph.Nodes)
}

func copyChunks(t *testing.T, source, target *Store, m Manifest) {
	t.Helper()
	for _, hash := range m.ChunkHashes() {
		block, err := source.ReadChunk(hash)
		if err != nil {
			t.Fatal(err)
		}
		if err := target.WriteChunk(hash, block); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOfflineConflictRetainsBothVersionsAndWorktree(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo")
	desk := filepath.Join(base, "desk")
	writeFixture(t, root, "file.txt", "original")
	runGit(t, root, "init", "-q")
	runGit(t, root, "add", "file.txt")
	settings, _ := json.Marshal(deskBindings{Projects: []string{root}})
	writeFixture(t, desk, "desk.json", string(settings))
	open := func(name string) *Store {
		t.Helper()
		s, err := Open(filepath.Join(base, name))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	local, remote := open("local"), open("remote")
	scan := func(text string) Manifest {
		t.Helper()
		writeFixture(t, root, "file.txt", text)
		m, err := local.Scan(context.Background(), desk, []string{root})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	commit := func(store *Store, parent string, snapshot Manifest, conflict bool) {
		t.Helper()
		result, err := store.Commit(parent, snapshot)
		if err != nil || result.Conflict != conflict {
			t.Fatalf("commit %+v, %v", result, err)
		}
	}
	original := scan("original")
	commit(local, "", original, false)
	copyChunks(t, local, remote, original)
	commit(remote, "", original, false)
	server := scan("server edit")
	copyChunks(t, local, remote, server)
	commit(remote, original.Revision, server, false)
	commit(remote, original.Revision, server, false)

	offline := scan("offline edit")
	commit(local, original.Revision, offline, false)
	copyChunks(t, local, remote, offline)
	commit(remote, original.Revision, offline, true)
	commit(remote, original.Revision, offline, true)
	remote = open("remote")
	local = open("local")
	for _, check := range []struct {
		store *Store
		want  Manifest
	}{{local, offline}, {remote, server}} {
		got, err := check.store.Manifest()
		if err != nil || got.Revision != check.want.Revision {
			t.Fatalf("head revision %s, expected %s, %v", got.Revision, check.want.Revision, err)
		}
	}
	for _, check := range []struct {
		version Manifest
		want    string
	}{{server, "server edit"}, {offline, "offline edit"}} {
		dir, err := remote.Materialize(check.version.Revision, offline.Repositories[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "files", "file.txt"))
		if err != nil || string(got) != check.want {
			t.Fatalf("materialized %s, want %s, %v", got, check.want, err)
		}
	}
	got, err := os.ReadFile(filepath.Join(root, "file.txt"))
	if err != nil || string(got) != "offline edit" {
		t.Fatalf("worktree changed: %s, %v", got, err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	got, err = local.ReadLocal(root, "file.txt")
	if err != nil || string(got) != "offline edit" {
		t.Fatalf("copy unavailable without working tree: %s, %v", got, err)
	}
	got, err = local.ReadLocal(root, "")
	if err != nil || !json.Valid(got) {
		t.Fatalf("cached graph unavailable without working tree: %v", err)
	}
	if _, err := local.ReadLocal(root, "../desk/desk.json"); err == nil {
		t.Fatal("read outside committed snapshot")
	}
}

func TestRejectsUnsafeManifestAndChunks(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", "/absolute", "safe/.git/config", "C:\\file", "safe/.env"} {
		m := Manifest{Repositories: []Repository{{ID: digest([]byte("repo")), Name: "demo", Files: []File{{Path: path}}}}}
		if _, err := s.Commit("", m); err == nil {
			t.Fatalf("accepted unsafe path %q", path)
		}
	}
	if err := s.WriteChunk(digest([]byte("expected")), []byte("different")); err == nil {
		t.Fatal("accepted content inconsistent with hash")
	}
	if _, err := s.ReadChunk("../outside"); err == nil {
		t.Fatal("accepted invalid hash")
	}
}
