package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/host"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errMismatch = errors.New("источник, копия или закрытый профиль изменились. Существующий каталог оставлен без изменений")
var errUnsafeRoot = errors.New("используйте отдельный новый каталог вне данных и обычные локальные файлы без символических ссылок")

type WorkspaceReport struct {
	Counts map[string]int64
	Files  int
	Ready  bool
	Reused bool
}

type workspaceReceipt struct {
	Snapshot string
	Profile  string
	Archive  string
}

// Каталог всех файлов сверяется целиком, включая файлы без текущих ссылок.
// При отсутствии корня допустим только пустой список вложений.
func workspaceFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return files, nil
	}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if name == root || !d.Type().IsRegular() {
			return errUnsafeRoot
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		sum, err := sha256File(name)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = sum
		return nil
	})
	return files, err
}

func workspaceSource(c *config.Config, st *store.Store) (WorkspaceReport, map[string]string, error) {
	var result WorkspaceReport
	closed, err := st.ClosedWorkspace()
	if err != nil {
		return result, nil, err
	}
	if closed {
		return result, nil, store.ErrClosedProfile
	}
	result.Counts, err = st.WorkspaceInventory()
	if err != nil {
		return result, nil, err
	}
	root := FilesPath(c)
	files, err := workspaceFiles(root)
	if err != nil {
		return result, nil, err
	}
	result.Files = len(files)
	err = st.CheckWorkspaceFiles(func(key, path, digest string) error {
		if key == "" && path != "" {
			rel, e := filepath.Rel(root, path)
			if e != nil {
				return errUnsafeRoot
			}
			key = filepath.ToSlash(rel)
		}
		if !filepath.IsLocal(key) || files[key] == "" || digest != "" && files[key] != digest {
			return errors.New("есть недоступное или изменённое вложение. Восстановите локальную копию до переноса")
		}
		return nil
	})
	return result, files, err
}

func checkTarget(c *config.Config, dst string) (string, error) {
	dir, err := filepath.Abs(dst)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return "", err
	}
	target := filepath.Join(parent, filepath.Base(dir))
	for _, path := range []string{c.Data, FilesPath(c), filepath.Dir(DBPath(c))} {
		root, err := filepath.EvalSymlinks(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return "", err
		}
		// На macOS и Windows регистр может не отличать два имени.
		if rel, err := filepath.Rel(strings.ToLower(root), strings.ToLower(target)); err == nil && filepath.IsLocal(rel) {
			return "", errUnsafeRoot
		}
	}
	return target, nil
}

func sameWorkspace(in, want map[string]int64) bool {
	for name, n := range want {
		v, ok := in[name]
		if !ok || n != v {
			return false
		}
	}
	return true
}

func verifyWorkspace(dst string, st *store.Store, files map[string]string, r WorkspaceReport) error {
	f := filepath.Join(dst, "source", "sema.db")
	data, err := os.ReadFile(filepath.Join(dst, "receipt.json"))
	var rec workspaceReceipt
	if err != nil || json.Unmarshal(data, &rec) != nil {
		return errMismatch
	}
	for path, want := range map[string]string{f: rec.Profile, filepath.Join(dst, "original.tgz"): rec.Archive} {
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			return errMismatch
		}
		got, err := sha256File(path)
		if err != nil || got != want {
			return errMismatch
		}
	}
	physical, err := workspaceFiles(filepath.Join(dst, "source", "files"))
	if err != nil || !maps.Equal(physical, files) {
		return errMismatch
	}
	tmp, err := os.MkdirTemp(dst, ".verify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	snap := filepath.Join(tmp, "source.db")
	if err = st.SnapshotTo(snap); err != nil {
		return err
	}
	hash, err := sha256File(snap)
	// Старые квитанции содержат хеш исходного снимка. Новые архивы
	// исключают историю памяти, поэтому повторяем обработку на временной копии.
	if err == nil && hash != rec.Snapshot {
		if err = store.RemoveMemoryHistoryFromSnapshot(snap); err != nil {
			return err
		}
		hash, err = sha256File(snap)
	}
	if err != nil || hash != rec.Snapshot {
		return errMismatch
	}
	sealed, err := store.OpenReadOnly(f)
	if err != nil {
		return err
	}
	defer sealed.Close()
	ok, err := sealed.ClosedWorkspace()
	if err != nil || !ok {
		return errMismatch
	}
	counts, err := sealed.WorkspaceInventory()
	if err != nil || !sameWorkspace(counts, r.Counts) {
		return errMismatch
	}
	return nil
}

// Один и тот же барьер до первой копии и до возврата готового профиля.
// Inspect без ключа проверяет только целостность архива. Для переноса
// защищённой базы нужна положительная проверка ключа самой установки.
func checkWorkspaceKey(st *store.Store, raw string) error {
	_, sealed := st.SecretCounts()
	if sealed == 0 && st.Setting(store.VaultCheckKey, "") == "" {
		return nil
	}
	if box, err := secret.NewFromEnv(raw); err == nil && box != nil {
		st.UseSecretBox(box)
		if ok, known := st.KeyMatches(); known && ok {
			return nil
		}
	}
	return errors.New("не удалось подтвердить ключ исходной базы. Укажите её ключ или фразу восстановления и повторите перенос")
}

// PrepareWorkspace делает только опись при пустом dst. Миграции и пометка
// выполняются на распакованной копии, ни один фоновый процесс не стартует.
func PrepareWorkspace(c *config.Config, dst string) (WorkspaceReport, error) {
	var report WorkspaceReport
	lock, err := host.Acquire(c.Data)
	if err != nil {
		return report, err
	}
	defer lock.Release()
	info, err := os.Lstat(DBPath(c))
	if err != nil || !info.Mode().IsRegular() {
		return report, errUnsafeRoot
	}
	st, err := store.OpenReadOnly(DBPath(c))
	if err != nil {
		return report, err
	}
	defer st.Close()
	report, files, err := workspaceSource(c, st)
	if err != nil || dst == "" {
		return report, err
	}
	key := os.Getenv(c.KeyEnvName())
	if err = checkWorkspaceKey(st, key); err != nil {
		return report, err
	}
	target, err := checkTarget(c, dst)
	if err != nil {
		return report, err
	}
	if stat, e := os.Lstat(target); e == nil {
		if !stat.IsDir() {
			return report, errUnsafeRoot
		}
		if e = verifyWorkspace(target, st, files, report); e != nil {
			return report, e
		}
		report.Ready = true
		report.Reused = true
		return report, nil
	} else if !os.IsNotExist(e) {
		return report, e
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".workspace-*")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, "original.tgz")
	if err = Make(c, archive, false); err != nil {
		return report, err
	}
	if err = os.Chmod(archive, 0600); err != nil {
		return report, err
	}
	ins, tmp, err := Inspect(archive, key, stage)
	if tmp != "" {
		defer os.RemoveAll(tmp)
	}
	if err != nil {
		return report, err
	}
	if len(ins.Troubles) != 0 || len(ins.Inventory.MirrorOnly) != 0 || !maps.Equal(files, ins.Inventory.Files) {
		return report, errors.New("архив не прошёл проверку базы, вложений или ключа")
	}
	copyDB := filepath.Join(tmp, dbInBackup)
	clone, err := store.Open(copyDB)
	if err != nil {
		return report, err
	}
	counts, err := clone.WorkspaceInventory()
	if err == nil && !sameWorkspace(counts, report.Counts) {
		err = errMismatch
	}
	if err == nil {
		err = clone.SealWorkspace()
	}
	if closeErr := clone.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return report, err
	}
	source := filepath.Join(stage, "source")
	if err = os.Mkdir(source, 0700); err != nil {
		return report, err
	}
	if err = os.Rename(copyDB, filepath.Join(source, dbInBackup)); err != nil {
		return report, err
	}
	if len(files) > 0 {
		if err = os.Rename(filepath.Join(tmp, "files"), filepath.Join(source, "files")); err != nil {
			return report, err
		}
	}
	if err = os.RemoveAll(tmp); err != nil {
		return report, err
	}
	rec := workspaceReceipt{Snapshot: ins.Inventory.DB}
	if rec.Profile, err = sha256File(filepath.Join(source, dbInBackup)); err != nil {
		return report, err
	}
	if rec.Archive, err = sha256File(archive); err != nil {
		return report, err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return report, err
	}
	if err = os.WriteFile(filepath.Join(stage, "receipt.json"), raw, 0600); err != nil {
		return report, err
	}
	if err = verifyWorkspace(stage, st, files, report); err != nil {
		return report, err
	}
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		return report, errMismatch
	}
	if err = os.Rename(stage, target); err != nil {
		return report, fmt.Errorf("публикация профиля: %w", err)
	}
	report.Ready = true
	return report, nil
}
