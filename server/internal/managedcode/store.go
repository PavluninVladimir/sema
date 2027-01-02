// Package managedcode хранит снимки явно выбранных рабочих деревьев Git.
package managedcode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const MaxChunkSize = 512 << 10
const maxFileSize = 32 << 20

type Label struct {
	Name  string `json:"name"`
	Order uint16 `json:"order"`
	Part  string `json:"part,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type File struct {
	Path       string   `json:"path"`
	Size       int      `json:"size"`
	Executable bool     `json:"executable,omitempty"`
	Chunks     []string `json:"chunks,omitempty"`
}

type Folder struct {
	Project string `json:"project,omitempty"`
	Label   Label  `json:"label"`
}

type Repository struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Project string            `json:"project,omitempty"`
	Label   Label             `json:"label"`
	Folders map[string]Folder `json:"folders,omitempty"`
	Files   []File            `json:"files,omitempty"`
	Graph   File              `json:"graph"`
}

type Manifest struct {
	Revision     string       `json:"revision"`
	Repositories []Repository `json:"repositories,omitempty"`
}

func (m Manifest) ChunkHashes() []string {
	var hashes []string
	seen := make(map[string]bool)
	for _, repo := range m.Repositories {
		for _, file := range repo.Files {
			for _, hash := range file.Chunks {
				if !seen[hash] {
					hashes = append(hashes, hash)
					seen[hash] = true
				}
			}
		}
		for _, hash := range repo.Graph.Chunks {
			if !seen[hash] {
				hashes = append(hashes, hash)
				seen[hash] = true
			}
		}
	}
	return hashes
}

type Result struct {
	Revision string `json:"revision"`
	Current  string `json:"current"`
	Conflict bool   `json:"conflict"`
}

type Store struct {
	dir     string
	mu      *sync.Mutex
	cache   *scanCache
	managed *managedLocation
}

var storeLocks sync.Map
var storeScanCaches sync.Map

func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("не задан каталог снимков кода")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range managedDirectories {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	return storeAt(dir), nil
}

func storeAt(dir string) *Store {
	mu, _ := storeLocks.LoadOrStore(dir, new(sync.Mutex))
	cache, _ := storeScanCaches.LoadOrStore(dir, &scanCache{})
	return &Store{dir: dir, mu: mu.(*sync.Mutex), cache: cache.(*scanCache)}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validHash(hash string) bool {
	decoded, err := hex.DecodeString(hash)
	return err == nil && len(decoded) == sha256.Size && hash == strings.ToLower(hash)
}

func (s *Store) ReadChunk(hash string) ([]byte, error) {
	if !validHash(hash) {
		return nil, errors.New("некорректный идентификатор блока кода")
	}
	part, err := readLimited(filepath.Join(s.dir, "chunks", hash), MaxChunkSize)
	if err == nil && digest(part) != hash {
		return nil, errors.New("содержимое блока кода повреждено")
	}
	return part, err
}

func readLimited(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if len(data) > limit {
		return nil, errors.New("превышен размер файла снимка кода")
	}
	return data, err
}

func (s *Store) WriteChunk(hash string, data []byte) error {
	if len(data) == 0 || len(data) > MaxChunkSize || hash != digest(data) {
		return errors.New("некорректный блок кода")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.allowMutation(); err != nil {
		return err
	}
	path := filepath.Join(s.dir, "chunks", hash)
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicWrite(path, data)
}

func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) Manifest() (Manifest, error) {
	head, err := readLimited(filepath.Join(s.dir, "head"), sha256.Size*2)
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, nil
	}
	if err != nil {
		return Manifest{}, err
	}
	return s.Revision(string(head))
}

func (s *Store) Revision(revision string) (Manifest, error) {
	if !validHash(revision) {
		return Manifest{}, errors.New("некорректная версия снимка кода")
	}
	file, err := os.Open(filepath.Join(s.dir, "revisions", revision))
	if err != nil {
		return Manifest{}, err
	}
	defer file.Close()
	return decodeRevision(file, revision)
}

func decodeRevision(file io.Reader, revision string) (Manifest, error) {
	var manifest Manifest
	body, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return manifest, err
	}
	if len(body) > maxFileSize {
		return manifest, errors.New("превышен размер описи снимка кода")
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return manifest, err
	}
	if manifest.Revision != revision {
		return Manifest{}, errors.New("версия снимка кода повреждена")
	}
	return manifest.identified()
}

func (m Manifest) identified() (Manifest, error) {
	revision := m.Revision
	m.Revision = ""
	body, err := json.Marshal(m)
	if err != nil {
		return Manifest{}, err
	}
	m.Revision = digest(body)
	if revision != "" && revision != m.Revision {
		return Manifest{}, errors.New("идентификатор не соответствует снимку кода")
	}
	return m, nil
}

func (s *Store) Commit(base string, m Manifest) (Result, error) {
	m, err := m.identified()
	if err != nil {
		return Result{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.allowMutation(); err != nil {
		return Result{}, err
	}
	current, err := s.Manifest()
	if err != nil {
		return Result{}, err
	}
	result := Result{Revision: m.Revision, Current: current.Revision}
	if current.Revision == m.Revision {
		return result, nil
	}
	if err := s.verify(m); err != nil {
		return Result{}, err
	}
	body, err := json.Marshal(m)
	if err != nil {
		return Result{}, err
	}
	if len(body) > maxFileSize {
		return Result{}, errors.New("превышен размер описи снимка кода")
	}
	if err := atomicWrite(filepath.Join(s.dir, "revisions", m.Revision), body); err != nil {
		return Result{}, err
	}
	if base != current.Revision {
		result.Conflict = true
		return result, atomicWrite(filepath.Join(s.dir, "conflicts", m.Revision), []byte(current.Revision))
	}
	result.Current = m.Revision
	return result, atomicWrite(filepath.Join(s.dir, "head"), []byte(m.Revision))
}

func (s *Store) verify(m Manifest) error {
	ids := make(map[string]bool)
	for _, repo := range m.Repositories {
		if !validHash(repo.ID) || ids[repo.ID] || !safeName(repo.Name) {
			return errors.New("некорректный репозиторий в снимке")
		}
		ids[repo.ID] = true
		for folder := range repo.Folders {
			if !allowedPath(folder) {
				return errors.New("некорректная привязка папки в снимке кода")
			}
		}
		paths := map[string]bool{}
		for _, file := range repo.Files {
			folded := strings.ToLower(file.Path)
			if paths[folded] || !allowedPath(file.Path) {
				return errors.New("некорректный путь в снимке кода")
			}
			paths[folded] = true
			if err := s.verifyFile(file); err != nil {
				return err
			}
		}
		for name := range paths {
			for parent := filepath.ToSlash(filepath.Dir(name)); parent != "."; parent = filepath.ToSlash(filepath.Dir(parent)) {
				if paths[parent] {
					return errors.New("путь одновременно является файлом и каталогом")
				}
			}
		}
		if repo.Graph.Path != "graph.json" || repo.Graph.Size == 0 || repo.Graph.Executable {
			return errors.New("некорректный граф кода")
		}
		if err := s.verifyFile(repo.Graph); err != nil {
			return err
		}
		if err := s.verifyGraph(repo); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) verifyFile(file File) error {
	if file.Size < 0 || file.Size > maxFileSize || len(file.Chunks) != (file.Size+MaxChunkSize-1)/MaxChunkSize {
		return errors.New("некорректный размер файла в снимке кода")
	}
	size := 0
	for _, hash := range file.Chunks {
		block, err := s.ReadChunk(hash)
		if err != nil {
			return fmt.Errorf("блок снимка кода: %w", err)
		}
		if len(block) != min(file.Size-size, MaxChunkSize) {
			return errors.New("некорректный размер блока в снимке кода")
		}
		size += len(block)
	}
	return nil
}

// Materialize возвращает отдельную копию. Ни один путь из описи не адресует рабочее дерево.
func (s *Store) Materialize(revision string, repoID string) (string, error) {
	manifest, err := s.Revision(revision)
	if err != nil {
		return "", err
	}
	for _, repo := range manifest.Repositories {
		if repo.ID == repoID {
			return s.materialize(revision, repo)
		}
	}
	return "", os.ErrNotExist
}

func (s *Store) materialize(revision string, repo Repository) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.allowMutation(); err != nil {
		return "", err
	}
	dir := filepath.Join(s.dir, "copies", revision+"-"+repo.ID)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".copy-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := os.Mkdir(filepath.Join(tmp, "files"), 0o700); err != nil {
		return "", err
	}
	if err := s.writeFile(tmp, repo.Graph); err != nil {
		return "", err
	}
	for _, file := range repo.Files {
		if err := s.writeFile(filepath.Join(tmp, "files"), file); err != nil {
			return "", err
		}
	}
	return dir, os.Rename(tmp, dir)
}

func (s *Store) writeFile(dir string, file File) error {
	path := filepath.Join(dir, filepath.FromSlash(file.Path))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if file.Executable {
		mode = 0o700
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, hash := range file.Chunks {
		block, err := s.ReadChunk(hash)
		if err != nil {
			return err
		}
		if _, err := out.Write(block); err != nil {
			return err
		}
	}
	return out.Close()
}
