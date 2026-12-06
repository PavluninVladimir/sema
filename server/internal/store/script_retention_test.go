package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestScriptRetentionKeepsLiveChangesAfterBackup(t *testing.T) {
	live, err := Open(filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	snapshot, err := Open(filepath.Join(t.TempDir(), "snapshot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()

	for _, st := range []*Store{live, snapshot} {
		for _, title := range []string{"Изменённый", "Запущенный", "Запланированный", "Давно без запусков"} {
			id, err := st.CreateScript(title, "return 1;")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.db.Exec("UPDATE scripts SET created_at = date('now','-31 days') WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := live.SaveScript(1, "Изменённый", "return 2;"); err != nil {
		t.Fatal(err)
	}
	if _, err := live.BeginScriptRun(2); err != nil {
		t.Fatal(err)
	}
	if err := live.CreateTask(&Task{Title: "По расписанию", Kind: "script", ScriptID: 3}); err != nil {
		t.Fatal(err)
	}
	report, err := live.DeleteBackedUpScripts(snapshot, "копии/Сёма.tgz", time.Now().AddDate(0, 0, -30))
	if err != nil || len(report.IDs) != 1 || report.IDs[0] != 4 {
		t.Fatalf("должен удалиться только исходный неиспользуемый скрипт: %+v, %v", report, err)
	}
	if err := live.CreateTask(&Task{Title: "Устаревшая форма", Kind: "script", ScriptID: 4}); err == nil {
		t.Fatal("задача привязалась к очищенному скрипту")
	}
}
