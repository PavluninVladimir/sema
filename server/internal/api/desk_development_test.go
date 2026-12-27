package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevelopmentDesk(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, st := testServer(t)
	if _, e := s.buildScreenForPhone(developmentScreen, "", "", 0, false, false); e == nil {
		t.Fatal("доступ извне")
	}
	req := actionRequest{Action: "development_role", Target: "0/new", Params: map[string]string{"name": "Review", "prompt": "Check", "model": "small"}}
	if _, e := s.execute(req); e == nil {
		t.Fatal("нет разрешения Desk")
	}
	req.desk = true
	if _, e := s.execute(req); e != nil {
		t.Fatal(e)
	}
	if _, e := s.execute(req); e == nil {
		t.Fatal("устаревшая версия")
	}
	doc, e := s.buildScreenForPhone(developmentScreen, "", "", 0, false, false, deskLayout)
	if e != nil || doc.ActivePanel != developmentScreen || findByID(doc.Components, "dev-role-0") == nil {
		t.Fatal(e, doc)
	}
	dir := filepath.Join(home, ".sema-agent", "development")
	req.Action = "development_export"
	req.Target = "1"
	if _, e = s.execute(req); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "desk-catalog.json"))
	if e != nil || !strings.Contains(string(b), "Review") {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "settings.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	req.Action = "development_import"
	if _, e = s.execute(req); e != nil {
		t.Fatal(e)
	}
	if _, v, e := st.DevelopmentCatalog(); e != nil || v != 2 {
		t.Fatal(v, e)
	}
	req.Action = "development_revoke"
	if _, e = s.execute(req); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, "revocation")); e != nil {
		t.Fatal(e)
	}
}
