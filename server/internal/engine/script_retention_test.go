package engine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/backup"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/yadisk"
)

func TestVerifiedBackupPrunesInactiveScripts(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	e.conf.DB = filepath.Join(e.DataDir(), "test.db")
	if err := st.SetSetting("backup.on", "1"); err != nil {
		t.Fatal(err)
	}
	disk := raiseDisk(t, false)
	e.diskForTest = func() (*yadisk.Client, string, error) {
		return yadisk.NewForTests(disk.host.URL, "fixture"), "Сёма/копии", nil
	}
	id, err := st.CreateScript("Старый", "return 42;")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", e.conf.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE scripts SET created_at=? WHERE id=?", time.Now().AddDate(0, 0, -31).UTC().Format(time.RFC3339), id); err != nil {
		t.Fatal(err)
	}
	scheduled, err := st.CreateScript("По расписанию", "return 43;")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := st.CreateScript("Недавний", "return 44;")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE scripts SET created_at=? WHERE id=?", time.Now().AddDate(0, 0, -31).UTC().Format(time.RFC3339), scheduled); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTask(&store.Task{Title: "По расписанию", ScriptID: scheduled, Kind: "script", Schedule: "7:00"}); err != nil {
		t.Fatal(err)
	}
	// Сломанная выгрузка и нулевой срок не удаляют даже очевидно старую запись.
	disk.notStore = true
	e.backupPass(context.Background())
	if _, err := st.Script(id); err != nil {
		t.Fatalf("скрипт удалён без бэкапа: %v", err)
	}
	disk.notStore = false
	if err := st.SetSetting(ScriptRetentionKey, "0"); err != nil {
		t.Fatal(err)
	}
	e.backupPass(context.Background())
	if _, err := st.Script(id); err != nil {
		t.Fatalf("скрипт удалён при выключенной очистке: %v", err)
	}
	if err := st.SetSetting(ScriptRetentionKey, "30"); err != nil {
		t.Fatal(err)
	}
	result := e.backupPass(context.Background())
	if !strings.Contains(result, "сверена на Диске") {
		t.Fatalf("копия не проверена: %s", result)
	}
	if _, err := st.Script(id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("старый скрипт остался в базе после проверенной копии: %v", err)
	}
	for _, retained := range []int64{scheduled, fresh} {
		if _, err := st.Script(retained); err != nil {
			t.Fatalf("нужный скрипт %d удалён: %v", retained, err)
		}
	}
	report := e.LastScriptCleanup()
	if !strings.HasPrefix(report.Archive, "Сёма/копии/") || len(report.IDs) != 1 || report.IDs[0] != id {
		t.Fatalf("источник восстановления: %+v", report)
	}
	tmp := t.TempDir()
	copyPath := filepath.Join(tmp, filepath.Base(report.Archive))
	if err := os.WriteFile(copyPath, disk.accepted["disk:/"+report.Archive], 0o600); err != nil {
		t.Fatal(err)
	}
	inspection, dir, err := backup.Inspect(copyPath, "", tmp)
	if err != nil || len(inspection.Troubles) > 0 {
		t.Fatalf("выгруженная копия не открылась: %+v, %v", inspection, err)
	}
	snapshot, err := store.OpenReadOnly(filepath.Join(dir, "sema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if script, err := snapshot.Script(id); err != nil || script.Code != "return 42;" {
		t.Fatalf("исходный скрипт не найден в копии: %+v, %v", script, err)
	}

}
