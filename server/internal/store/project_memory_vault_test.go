package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func TestProjectMemoryVaultMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, err := secret.New("synthetic key for tests only")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(err)
	s.UseSecretBox(box)
	check(s.EnsureKeyCheck())
	check(s.CreatePersonalProject("mikrotik", ProjectMemoryVaultProject))
	for id := 3; id <= 11; id++ {
		kind := "fact"
		if id == 11 {
			kind = "lesson"
		}
		_, err := s.db.Exec("INSERT INTO memories(id,kind,area,text,agent,model,created) VALUES(?,?,?,?, '', '', '')",
			id, kind, ProjectMemoryVaultArea, fmt.Sprintf("synthetic-%d ⏎\n", id))
		check(err)
	}
	target, err := OpenProjectMemoryVault(path, box)
	check(err)
	defer target.Close()
	source, err := OpenReadOnly(path)
	check(err)
	defer source.Close()
	records, err := source.ReadProjectMemoryVault()
	check(err)
	if len(records) != 8 || records[0].ID != 3 || records[7].ID != 10 {
		t.Fatal("wrong selection")
	}
	check(target.ImportProjectMemoryVault("mikrotik", records))
	check(target.ImportProjectMemoryVault("mikrotik", records))
	confirmed, err := target.ReadVerifiedProjectMemoryVault("mikrotik")
	check(err)
	for _, record := range records {
		if confirmed[int64(record.ID)] != record.Text {
			t.Fatalf("readback mismatch for %d", record.ID)
		}
	}
	links, err := target.ProjectSecrets("mikrotik", true)
	check(err)
	if len(links) != 8 {
		t.Fatalf("got %d links", len(links))
	}
	var plain, unchanged int
	check(s.db.QueryRow("SELECT COUNT(*) FROM secrets WHERE value LIKE '%synthetic-%'").Scan(&plain))
	check(s.db.QueryRow("SELECT COUNT(*) FROM memories WHERE area=?", ProjectMemoryVaultArea).Scan(&unchanged))
	if plain != 0 || unchanged != 9 {
		t.Fatalf("plaintext or source changed: %d %d", plain, unchanged)
	}
	wrong, err := secret.New("wrong key")
	check(err)
	if open, err := OpenProjectMemoryVault(path, wrong); err == nil {
		open.Close()
		t.Fatal("wrong key accepted")
	}
	records[7].Text = "conflicting synthetic text"
	if err := target.ImportProjectMemoryVault("mikrotik", records); err == nil {
		t.Fatal("conflicting value overwritten")
	}
	if err := target.ImportProjectMemoryVault("another-project", records); err == nil {
		t.Fatal("wrong project accepted")
	}
	var exported int
	private := fullProfileRecords["private"]
	check(s.db.QueryRow("SELECT COUNT(*) FROM " + private.name + " WHERE " + private.where).Scan(&exported))
	if exported != 0 || !strings.Contains(private.where, projectMemoryVaultPrefix) {
		t.Fatal("migrated records can enter profile export")
	}
}

func TestProjectMemoryVaultTopicAndMasking(t *testing.T) {
	records := []ProjectMemoryVaultRecord{
		{3, "Synthetic note wg-server, password: ***"},
		{4, "Synthetic note home-hotspot [REDACTED]"},
		{5, "Synthetic note wechat-wg-monitor webhook"},
		{6, "Synthetic note with no recognized topic\n***\n"},
	}
	want := []string{"WireGuard · сервер", "Сертификат портала", "Мониторинг VPS", "Защищённая запись 6"}
	for i, r := range records {
		if got := projectMemoryTitle(r); got != want[i] {
			t.Errorf("entry %d got unexpected topic: %q", r.ID, got)
		}
	}
	if got := CountMaskedProjectMemoryRecords(records); got != 2 {
		t.Errorf("got %d masked notes", got)
	}
}
