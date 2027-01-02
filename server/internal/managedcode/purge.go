package managedcode

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const managedScope = "full-profile-code"
const pendingPurgeName = "purge-pending"
const completedPurgeName = "purged"

var managedDirectories = [...]string{"chunks", "revisions", "conflicts", "copies"}

var ErrPurgeConflict = errors.New("версия кода изменилась или в копии есть конфликт")

var errManagedClosed = errors.New("серверная копия кода закрыта после возврата")

type managedLocation struct {
	dataDir  string
	peer     string
	binding  string
	baseInfo fs.FileInfo
	pairInfo fs.FileInfo
}

// OpenManaged открывает отдельное хранилище подтверждённой пары в каталоге данных.
func OpenManaged(dataDir, peer, binding string) (*Store, error) {
	if dataDir == "" || !safeName(peer) || !validHash(binding) {
		return nil, errors.New("некорректное хранилище пары")
	}
	canonical, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return nil, err
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return nil, err
	}
	baseInfo, err := os.Lstat(canonical)
	if err != nil {
		return nil, err
	}
	s := storeAt(filepath.Join(canonical, managedScope, peer, binding))
	s.managed = &managedLocation{
		dataDir: canonical, peer: peer, binding: binding, baseInfo: baseInfo,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.managed.open(true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	s.managed.pairInfo, err = root.Stat(".")
	if err != nil {
		return nil, err
	}
	if name, _, err := purgeState(root); err != nil {
		return nil, err
	} else if name == "" {
		if err := ensureManagedDirs(root); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (l *managedLocation) open(create bool) (*os.Root, error) {
	base, err := os.OpenRoot(l.dataDir)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	info, err := base.Stat(".")
	if err != nil || !os.SameFile(info, l.baseInfo) {
		return nil, errors.New("каталог данных заменён")
	}
	scope, err := managedSubdir(base, managedScope, create)
	if err != nil {
		return nil, err
	}
	defer scope.Close()
	peer, err := managedSubdir(scope, l.peer, create)
	if err != nil {
		return nil, err
	}
	defer peer.Close()
	pair, err := managedSubdir(peer, l.binding, create)
	if err != nil {
		return nil, err
	}
	info, err = pair.Stat(".")
	if err != nil || (l.pairInfo != nil && !os.SameFile(info, l.pairInfo)) {
		pair.Close()
		return nil, errors.New("каталог пары заменён")
	}
	return pair, nil
}

func managedSubdir(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) && create {
		if err := parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("путь хранилища пары не является каталогом")
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := child.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		child.Close()
		return nil, errors.New("путь хранилища пары заменён")
	}
	return child, nil
}

func ensureManagedDirs(root *os.Root) error {
	for _, name := range managedDirectories {
		child, err := managedSubdir(root, name, true)
		if err != nil {
			return err
		}
		child.Close()
	}
	return nil
}

func (s *Store) allowMutation() error {
	if s.managed == nil {
		return nil
	}
	root, err := s.managed.open(false)
	if err != nil {
		return err
	}
	defer root.Close()
	if name, _, err := purgeState(root); err != nil {
		return err
	} else if name != "" {
		return errManagedClosed
	}
	return nil
}

func (s *Store) purgeRoot() (*os.Root, error) {
	if s.managed == nil {
		return nil, errors.New("очистка доступна только в хранилище пары")
	}
	return s.managed.open(false)
}

// VerifyPurge проверяет, что принимающая сторона может удалить копию с этой ревизией.
func (s *Store) VerifyPurge(expected string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.purgeRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	_, err = verifyPurge(root, expected)
	return err
}

// Purge удаляет только снимки этой пары. Вызывающая сторона обязана проверить
// готовность исходной копии и закрыть право обмена до вызова.
func (s *Store) Purge(expected string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.purgeRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	state, err := verifyPurge(root, expected)
	if err != nil {
		return err
	}
	if state == completedPurgeName {
		return syncPurgeDirectory(root)
	}
	if state == "" {
		if err := writePurgeMarker(root, expected); err != nil {
			return err
		}
	}
	// Сначала зафиксировать разрешённую очистку. После сбоя повтор с той
	// же ревизией дочищает только это хранилище, даже если head уже удалён.
	if err := syncPurgeDirectory(root); err != nil {
		return err
	}
	for _, name := range managedDirectories {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	if err := root.Remove("head"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := root.Rename(pendingPurgeName, completedPurgeName); err != nil {
		return err
	}
	return syncPurgeDirectory(root)
}

func verifyPurge(root *os.Root, expected string) (string, error) {
	if expected != "" && !validHash(expected) {
		return "", ErrPurgeConflict
	}
	state, revision, err := purgeState(root)
	if err != nil {
		return "", err
	}
	if state != "" {
		if revision != expected {
			return "", ErrPurgeConflict
		}
		return state, nil
	}
	conflicts, err := managedSubdir(root, "conflicts", false)
	if err != nil {
		return "", err
	}
	defer conflicts.Close()
	dir, err := conflicts.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if entries, err := dir.Readdirnames(1); len(entries) != 0 {
		return "", ErrPurgeConflict
	} else if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	head, err := readManagedSmall(root, "head", 64)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if head != expected || (head == "" && err == nil) {
		return "", ErrPurgeConflict
	}
	// Проверить целостность описи до необратимого шага.
	if head != "" {
		revisions, err := managedSubdir(root, "revisions", false)
		if err != nil {
			return "", err
		}
		defer revisions.Close()
		before, err := revisions.Lstat(head)
		if err != nil {
			return "", err
		}
		if !before.Mode().IsRegular() {
			return "", errors.New("некорректная опись снимка кода")
		}
		file, err := revisions.Open(head)
		if err != nil {
			return "", err
		}
		defer file.Close()
		after, err := file.Stat()
		if err != nil || !os.SameFile(before, after) {
			return "", errors.New("опись снимка кода заменена")
		}
		if _, err := decodeRevision(file, head); err != nil {
			return "", err
		}
	}
	return "", nil
}

func purgeState(root *os.Root) (string, string, error) {
	for _, name := range []string{pendingPurgeName, completedPurgeName} {
		marker, err := readManagedSmall(root, name, 65)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		revision, ok := strings.CutSuffix(marker, "\n")
		if !ok || (revision != "" && !validHash(revision)) {
			return "", "", errors.New("повреждена отметка очистки кода")
		}
		return name, revision, nil
	}
	return "", "", nil
}

func readManagedSmall(root *os.Root, name string, limit int64) (string, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !before.Mode().IsRegular() {
		return "", errors.New("некорректная служебная запись снимка")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		return "", errors.New("служебная запись снимка заменена")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(b) > int(limit) {
		return "", errors.New("некорректная служебная запись снимка")
	}
	return string(b), err
}

func writePurgeMarker(root *os.Root, revision string) error {
	tmp := ".purge-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(revision + "\n")
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, pendingPurgeName)
}

func syncPurgeDirectory(root *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// ResetAfterPurge открывает пустое хранилище после явной выдачи нового права.
// Текущая сессия очистки должна быть завершена.
func (s *Store) ResetAfterPurge() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.purgeRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	name, _, err := purgeState(root)
	if err != nil || name == "" {
		return err
	}
	if name != completedPurgeName {
		return errManagedClosed
	}
	if err := ensureManagedDirs(root); err != nil {
		return err
	}
	if err := root.Remove(completedPurgeName); err != nil {
		return err
	}
	return syncPurgeDirectory(root)
}
