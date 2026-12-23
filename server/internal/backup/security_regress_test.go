package backup

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWorkspaceMigrationSeparateRoots(t *testing.T) {
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var previous os.FileInfo
	for _, marker := range []string{"LocalCedar101", "AmberBirch202", "BlueMaple303"} {
		c := wsSample(t)
		key, value := rand.Text(), rand.Text()
		box, err := secret.New(key)
		check(err)
		db, err := store.Open(c.DB)
		check(err)
		db.UseSecretBox(box)
		if marker != "LocalCedar101" {
			check(db.EnsureKeyCheck())
		}
		check(db.SaveSecret(&store.Secret{Name: "api", Kind: store.SecretToken}, value))
		_, err = db.SaveMemory(&store.Memory{Kind: store.MemFact, Area: "project", Text: marker, Agent: "local"})
		check(err)
		check(db.Close())
		parent := t.TempDir()
		out := filepath.Join(parent, "closed")
		t.Setenv(c.KeyEnvName(), key)
		report, err := PrepareWorkspace(c, out)
		check(err)
		if !report.Ready || report.Reused {
			t.Fatal("не создан закрытый профиль")
		}
		snapshot := filepath.Join(out, "source")
		file, err := os.Stat(filepath.Join(snapshot, "files", "example.txt"))
		check(err)
		if previous != nil && os.SameFile(previous, file) {
			t.Fatal("между каталогами общий файл")
		}
		previous = file
		sealed, err := store.OpenReadOnly(filepath.Join(snapshot, dbInBackup))
		check(err)
		for _, query := range []string{"LocalCedar101", "AmberBirch202", "BlueMaple303"} {
			hits, _, err := sealed.MemoriesByFTS(query, 5)
			check(err)
			want := 0
			if query == marker {
				want = 1
			}
			if len(hits) != want {
				t.Fatal("индекс чужого профиля")
			}
		}
		check(sealed.Close())
		for _, wrong := range []string{rand.Text(), ""} {
			t.Setenv(c.KeyEnvName(), wrong)
			if plan, e := PrepareWorkspace(c, ""); e != nil || plan.Ready {
				t.Fatal("опись должна быть доступна отдельно от переноса")
			}
			for _, dest := range []string{out, filepath.Join(parent, "new")} {
				if report, e := PrepareWorkspace(c, dest); e == nil || report.Ready {
					t.Errorf("не подтверждён ключ, существующий каталог=%t, ключ пуст=%t", dest == out, wrong == "")
				}
			}
		}
		if _, err := os.Lstat(filepath.Join(parent, "new")); !os.IsNotExist(err) {
			t.Fatal("опубликован профиль без подходящего ключа")
		}
		t.Setenv(c.KeyEnvName(), key)
		report, err = PrepareWorkspace(c, out)
		check(err)
		if !report.Reused {
			t.Fatal("не распознан повтор")
		}
		for _, root := range []string{parent, c.Data} {
			check(filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				for _, prefix := range []string{".workspace-", ".backup-", ".verify-", "sema-restore-"} {
					if strings.HasPrefix(d.Name(), prefix) {
						t.Fatal("остался временный каталог")
					}
				}
				if d.IsDir() {
					return nil
				}
				raw, e := os.ReadFile(path)
				if e != nil {
					return e
				}
				if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(value)) {
					t.Fatal("ключ или секрет записан открыто")
				}
				return nil
			}))
		}
	}
}
