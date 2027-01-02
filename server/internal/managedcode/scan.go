package managedcode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type deskBindings struct {
	Projects []string          `json:"codeProjects"`
	Links    map[string]string `json:"codeFolderProjects"`
}

func bindings(deskDir string) (deskBindings, error) {
	var desk deskBindings
	body, err := readLimited(filepath.Join(deskDir, "desk.json"), 4<<20)
	if errors.Is(err, os.ErrNotExist) {
		return desk, nil
	}
	if err != nil {
		return desk, err
	}
	err = json.Unmarshal(body, &desk)
	return desk, err
}

func (b deskBindings) roots() []string {
	roots := slices.Clone(b.Projects)
	for root := range b.Links {
		roots = append(roots, root)
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// BoundRoots перечисляет привязки для просмотра состава перед подтверждением.
func BoundRoots(deskDir string) ([]string, error) {
	desk, err := bindings(deskDir)
	return desk.roots(), err
}

// AvailableRoots отбирает существующие корни Git для первоначального выбора.
func AvailableRoots(deskDir string) ([]string, error) {
	roots, err := BoundRoots(deskDir)
	if err != nil {
		return nil, err
	}
	var available []string
	for _, root := range roots {
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil || !filepath.IsAbs(root) || canonical != filepath.Clean(root) {
			continue
		}
		gitFile, err := os.Lstat(filepath.Join(root, ".git"))
		if err == nil && (gitFile.IsDir() || gitFile.Mode().IsRegular()) {
			available = append(available, root)
		}
	}
	return available, nil
}

// Scan читает только выбранные владельцем корни. Пустой выбор даёт пустой снимок.
func (s *Store) Scan(ctx context.Context, deskDir string, selected []string) (Manifest, error) {
	return s.scan(ctx, deskDir, selected, new(scanStats))
}

type scanStats struct {
	files, bytes, excludedPaths, excludedTypes, excludedContent, graphNodes, graphEdges int
}

func (s *scanStats) add(other scanStats) {
	s.files += other.files
	s.bytes += other.bytes
	s.excludedPaths += other.excludedPaths
	s.excludedTypes += other.excludedTypes
	s.excludedContent += other.excludedContent
	s.graphNodes += other.graphNodes
	s.graphEdges += other.graphEdges
}

type scanCache struct {
	mu    sync.Mutex
	repos map[string]cachedRepo
}

type cachedRepo struct {
	names string
	files map[string]fs.FileInfo
	repo  Repository
	stats scanStats
}

func sameSourceStat(before, after fs.FileInfo) bool {
	if before == nil || after == nil {
		return before == nil && after == nil
	}
	// Системные поля включают смену inode и времени изменения метаданных.
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return false
	}
	return os.SameFile(before, after) && before.Size() == after.Size() &&
		before.Mode() == after.Mode() && before.ModTime() == after.ModTime() &&
		reflect.DeepEqual(before.Sys(), after.Sys())
}

func (s *Store) scan(ctx context.Context, deskDir string, selected []string, stats *scanStats) (Manifest, error) {
	m := Manifest{}
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if len(selected) == 0 {
		s.cache.repos = nil
		return m.identified()
	}
	desk, err := bindings(deskDir)
	if err != nil {
		return m, err
	}
	roots := desk.roots()
	labels := map[string]Label{}
	body, err := readLimited(filepath.Join(deskDir, "code-labels.json"), 4<<20)
	if err == nil {
		if err := json.Unmarshal(body, &labels); err != nil {
			return m, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	selected = slices.Clone(selected)
	slices.Sort(selected)
	next := make(map[string]cachedRepo, len(selected))
	for _, root := range slices.Compact(selected) {
		if _, ok := slices.BinarySearch(roots, root); !ok {
			return Manifest{}, errors.New("выбранная папка больше не привязана к профилю")
		}
		repo, err := s.scanRepo(ctx, root, s.cache.repos[root])
		if err != nil {
			return Manifest{}, err
		}
		next[root] = repo
		repo.repo.Project = desk.Links[root]
		repo.repo.Label = labels[root]
		repo.repo.Folders = folderBindings(root, desk.Links, labels)
		stats.add(repo.stats)
		m.Repositories = append(m.Repositories, repo.repo)
	}
	s.cache.repos = next
	return m.identified()
}

func folderBindings(root string, links map[string]string, labels map[string]Label) map[string]Folder {
	folders := make(map[string]Folder)
	relative := func(name string) (string, bool) {
		p, ok := strings.CutPrefix(name, root+string(filepath.Separator))
		p = filepath.ToSlash(p)
		return p, ok && allowedPath(p)
	}
	for name, project := range links {
		if rel, ok := relative(name); ok {
			folders[rel] = Folder{Project: project, Label: labels[name]}
		}
	}
	for name, label := range labels {
		if rel, ok := relative(name); ok {
			folders[rel] = Folder{Project: links[name], Label: label}
		}
	}
	return folders
}

func safeName(name string) bool {
	stem, _, _ := strings.Cut(strings.ToLower(name), ".")
	switch stem {
	case "con", "aux", "prn", "nul", "com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
		"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9":
		return false
	}
	return name != "" && name != "." && name != ".." &&
		utf8.ValidString(name) && strings.TrimRight(name, ". ") == name &&
		!strings.ContainsAny(name, `/\:*?"<>|`) &&
		strings.IndexFunc(name, unicode.IsControl) < 0 && filepath.IsLocal(name)
}

func allowedPath(name string) bool {
	if !fs.ValidPath(name) || name == "." {
		return false
	}
	for component := range strings.SplitSeq(name, "/") {
		if !safeName(component) || excludedName(strings.ToLower(component)) {
			return false
		}
	}
	return true
}

func excludedName(name string) bool {
	switch name {
	case ".git", ".hg", ".svn", ".aws", ".ssh", ".gnupg", ".kube", ".sema", ".semaagent",
		".git-credentials", ".netrc", ".npmrc", ".pypirc", ".yarnrc", ".yarnrc.yml",
		".secrets", "secrets", "credentials", "credentials.json", "secrets.json", "secrets.yaml", "secrets.yml",
		"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".ds_store",
		"node_modules", "vendor", ".venv", "venv", "build", "dist", "target", "coverage", "out", ".next", ".nuxt",
		".turbo", ".cache", "__pycache__", "deriveddata", "cmake-build-debug", "cmake-build-release":
		return true
	}
	if name == ".env" || strings.HasPrefix(name, ".env.") || strings.HasPrefix(name, "docker-compose.override.") {
		return true
	}
	switch path.Ext(name) {
	case ".key", ".pem", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".o", ".a", ".so", ".dll", ".dylib", ".exe",
		".class", ".pyc", ".wasm", ".dmg", ".apk", ".ipa", ".msi", ".deb", ".rpm", ".appimage",
		".sqlite", ".sqlite3", ".db", ".zip", ".tar", ".gz", ".xz", ".7z", ".rar":
		return true
	}
	return false
}

var secretContent = regexp.MustCompile(`(?im)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|PuTTY-User-Key-File-|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|xox[baprs]-[A-Za-z0-9-]{10,}|sk-(?:proj-)?[A-Za-z0-9_-]{20,}|AIza[A-Za-z0-9_-]{30,})\b|\b(?:api[_-]?key|access[_-]?token|client[_-]?secret|auth[_-]?token|password)\s*["']?\s*[:=]\s*["'][^"'\r\n]{8,}["']`)

func confidential(data []byte) bool {
	return secretContent.Match(data) ||
		bytes.HasPrefix(data, []byte("\x7fELF")) ||
		bytes.HasPrefix(data, []byte("MZ")) ||
		bytes.HasPrefix(data, []byte{0xcf, 0xfa, 0xed, 0xfe}) ||
		bytes.HasPrefix(data, []byte{0xfe, 0xed, 0xfa, 0xcf})
}

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	args = append([]string{"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "GIT_") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}

func (s *Store) scanRepo(ctx context.Context, root string, previous cachedRepo) (cachedRepo, error) {
	cache := cachedRepo{files: make(map[string]fs.FileInfo)}
	repo, stats := &cache.repo, &cache.stats
	repo.ID, repo.Name = digest([]byte(root)), filepath.Base(root)
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || !filepath.IsAbs(root) || filepath.Clean(root) != resolved || !safeName(repo.Name) {
		return cache, errors.New("выбранная папка кода недоступна или её путь содержит символическую ссылку")
	}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return cache, err
	}
	defer rootFS.Close()
	info, err := rootFS.Stat(".")
	if err != nil {
		return cache, err
	}
	worktree, err := git(ctx, root, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if err != nil || string(worktree) != "true\n\n" {
		return cache, errors.New("привязка кода должна указывать на корень рабочего дерева Git")
	}
	names, err := git(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return cache, fmt.Errorf("не удалось перечислить файлы Git: %w", err)
	}
	current, err := os.Lstat(root)
	if err != nil || !os.SameFile(info, current) {
		return cache, errors.New("корень Git изменился при подготовке снимка")
	}
	cache.names = string(names)
	if previous.names == cache.names && previous.repo.ID != "" {
		unchanged := true
		for name, before := range previous.files {
			if err := ctx.Err(); err != nil {
				return cache, err
			}
			after, err := sourceStat(rootFS, name)
			if err != nil {
				return cache, err
			}
			if !sameSourceStat(before, after) {
				unchanged = false
				break
			}
		}
		if unchanged {
			return previous, nil
		}
	}
	paths := strings.Split(cache.names, "\x00")
	slices.Sort(paths)
	graph := newGraph(repo.Name)
	for _, name := range slices.Compact(paths) {
		if err := ctx.Err(); err != nil {
			return cache, err
		}
		if name == "" {
			continue
		}
		if !allowedPath(name) {
			stats.excludedPaths++
			continue
		}
		before, err := sourceStat(rootFS, name)
		if err != nil {
			return cache, err
		}
		cache.files[name] = before
		if before == nil {
			stats.excludedTypes++
			continue
		}
		data, after, err := readSource(rootFS, name, before)
		if err != nil {
			return cache, err
		}
		cache.files[name] = after
		if confidential(data) {
			stats.excludedContent++
			continue
		}
		stats.files++
		stats.bytes += len(data)
		file, err := s.capture(name, data)
		if err != nil {
			return cache, err
		}
		file.Executable = after.Mode().Perm()&0o111 != 0
		repo.Files = append(repo.Files, file)
		graph.add(name, data)
	}
	built := graph.finish()
	stats.graphNodes += len(built.Nodes)
	for _, node := range built.Nodes {
		stats.graphEdges += len(node.Out)
	}
	body, err := json.Marshal(built)
	if err != nil {
		return cache, err
	}
	repo.Graph, err = s.capture("graph.json", body)
	return cache, err
}

func sourceStat(root *os.Root, name string) (fs.FileInfo, error) {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		info, err := root.Lstat(strings.Join(parts[:i], "/"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, nil
		}
	}
	before, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil
	}
	return before, nil
}

func readSource(root *os.Root, name string, before fs.FileInfo) ([]byte, fs.FileInfo, error) {
	if before.Size() > maxFileSize {
		return nil, nil, fmt.Errorf("файл снимка кода больше %d МиБ: %s", maxFileSize>>20, name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(before, opened) {
		return nil, nil, errors.New("файл изменился при чтении снимка кода")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if len(data) > maxFileSize || before.Size() != int64(len(data)) ||
		before.Size() != after.Size() || before.ModTime() != after.ModTime() {
		return nil, nil, errors.New("файл изменился при чтении снимка кода")
	}
	return data, after, nil
}

func (s *Store) capture(name string, data []byte) (File, error) {
	file := File{Path: name, Size: len(data)}
	for start := 0; start < len(data); start += MaxChunkSize {
		part := data[start:min(start+MaxChunkSize, len(data))]
		hash := digest(part)
		if err := s.WriteChunk(hash, part); err != nil {
			return File{}, err
		}
		file.Chunks = append(file.Chunks, hash)
	}
	return file, nil
}
