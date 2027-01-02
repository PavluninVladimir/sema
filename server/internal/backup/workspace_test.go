package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/host"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func wsSample(t *testing.T) *config.Config {
	t.Helper()
	c := testConf(t)
	t.Setenv(c.KeyEnvName(), "")
	s, err := store.Open(c.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = os.MkdirAll(c.Files.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.Files.Dir, "example.txt")
	if err = os.WriteFile(path, []byte("тестовое вложение"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := sha256File(path)
	if err != nil {
		t.Fatal(err)
	}
	a := store.Attachment{Filename: "тест", Storage: "local", Key: "example.txt", SHA256: sum, Kind: "document"}
	if err = s.InsertAttachment(&a); err != nil {
		t.Fatal(err)
	}
	if err = s.AddFileSource(a.ID, "upload", "ref", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.SetSetting("migration.check", "до переноса"); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWorkspaceMigrationAndRestore(t *testing.T) {
	c := wsSample(t)
	original, err := store.OpenReadOnly(c.DB)
	if err != nil {
		t.Fatal(err)
	}
	workspace, node, err := original.FullProfileOrigin()
	original.Close()
	if err != nil || workspace == "" || node == "" {
		t.Fatalf("исходный профиль не закреплён: %q, %q, %v", workspace, node, err)
	}
	out := filepath.Join(t.TempDir(), "closed")
	before, err := PrepareWorkspace(c, "")
	if err != nil || before.Ready || before.Files != 1 || before.Counts["file_sources"] != 1 {
		t.Fatal("опись", before, err)
	}
	for _, again := range []bool{false, true} {
		r, err := PrepareWorkspace(c, out)
		if err != nil || !r.Ready || r.Reused != again || r.Counts["attachments"] != 1 || r.Counts["file_sources"] != 1 {
			t.Fatal("перенос", again, r, err)
		}
	}
	if s, err := store.Open(filepath.Join(out, "source", "sema.db")); !errors.Is(err, store.ErrClosedProfile) {
		if s != nil {
			s.Close()
		}
		t.Fatalf("запуск закрытого профиля: %v", err)
	}
	sealed, err := store.OpenReadOnly(filepath.Join(out, "source", "sema.db"))
	if err != nil {
		t.Fatal(err)
	}
	sealedWorkspace, sealedNode, err := sealed.FullProfileOrigin()
	sealedID, idErr := sealed.FullProfileWorkspace()
	sealed.Close()
	if err != nil || idErr != nil || sealedWorkspace != workspace || sealedNode != node || sealedID == workspace {
		t.Fatalf("закрытый профиль должен сохранить происхождение при смене ID: %q, %q, %q, %v, %v",
			sealedWorkspace, sealedNode, sealedID, err, idErr)
	}
	restore := testConf(t)
	if err = Restore(restore, filepath.Join(out, "original.tgz")); err != nil {
		t.Fatal(err)
	}
	for _, conf := range []*config.Config{c, restore} {
		s, err := store.Open(conf.DB)
		if err != nil {
			t.Fatal(err)
		}
		if currentWorkspace, currentNode, err := s.FullProfileOrigin(); err != nil || currentWorkspace != workspace || currentNode != node {
			t.Fatalf("происхождение изменилось: %q, %q, %v", currentWorkspace, currentNode, err)
		}
		v := s.Setting("migration.check", "")
		if v != "до переноса" || len(s.FileSources(1)) != 1 {
			t.Fatal("исчезли данные или связи")
		}
		s.Close()
		if raw, err := os.ReadFile(filepath.Join(conf.Files.Dir, "example.txt")); err != nil || string(raw) != "тестовое вложение" {
			t.Fatal("нет вложения", err)
		}
	}
	if err = os.WriteFile(filepath.Join(out, "source", "files", "example.txt"), []byte("замена"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareWorkspace(c, out); !errors.Is(err, errMismatch) {
		t.Fatal("изменённый профиль принят", err)
	}
}

func TestWorkspaceMigrationRejectsUnsafeSource(t *testing.T) {
	c := wsSample(t)
	out := filepath.Join(t.TempDir(), "closed")
	lock, err := host.Acquire(c.Data)
	if err != nil {
		t.Fatal(err)
	}
	_, err = PrepareWorkspace(c, out)
	lock.Release()
	if err == nil {
		t.Fatal("игнорируется замок работающего сервера")
	}
	if _, err = PrepareWorkspace(c, filepath.Join(c.Data, "bad")); err == nil {
		t.Fatal("вложенный каталог")
	}
	if err = os.WriteFile(filepath.Join(c.Files.Dir, "example.txt"), []byte("изменено"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareWorkspace(c, out); err == nil {
		t.Fatal("пропущен неверный хэш")
	}
	if err = os.Remove(filepath.Join(c.Files.Dir, "example.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareWorkspace(c, out); err == nil {
		t.Fatal("пропущен отсутствующий файл")
	}
	if _, err = os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("опубликован частичный профиль")
	}
}
