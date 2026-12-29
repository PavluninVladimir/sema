package api

import (
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/auth"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeskVault(t *testing.T) {
	fx := secretsAgentsFix(t)
	s, st := fx.S, fx.St
	get := func(screen string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(screen, err)
		}
		if d.Active != "vault" || d.Storable {
			t.Fatal(screen, d.Active, d.Storable)
		}
		raw, _ := json.Marshal(d)
		if strings.Contains(string(raw), "sensitive-value") {
			t.Fatal("поле попало в документ")
		}
		return d
	}
	home := get("vault")
	found := false
	for _, sc := range home.Screens {
		if sc.ID == "vault" {
			found = true
		}
	}
	if !found || len(home.ToolbarActions) == 0 {
		t.Fatal("нет входа или создания")
	}
	get(secretsScreen)
	get("settings:secrets@new")
	get("vault@new")
	if _, err := s.buildScreen("vault", "", "", 0); err == nil {
		t.Fatal("открыто вне Desk")
	}
	add := func(kind, title, folder, field string) string {
		t.Helper()
		req := actionRequest{Action: "vault_add", Target: kind, Params: map[string]string{"title": title, "folder": folder, field: "sensitive-value"}}
		if _, err := s.execute(req); err == nil {
			t.Fatal("запись вне Desk")
		}
		req.desk = true
		screen, err := s.execute(req)
		if err != nil {
			t.Fatal(err)
		}
		get(screen)
		id := strings.TrimPrefix(screen, "vault@")
		if _, ok := st.SecretValue(id); ok {
			t.Fatal("доступ через SecretValue")
		}
		if _, ok := st.ModuleSecretValue(id); ok {
			t.Fatal("доступ из модуля")
		}
		if _, ok := st.Secret(id); ok {
			t.Fatal("видно как технический секрет")
		}
		return id
	}
	folder := add("folder", "Личное", "", "")
	for _, k := range vaultTypes {
		if len(k.fields) == 0 {
			continue
		}
		get("vault@new~" + k.key)
		add(k.key, k.title, "Личное", k.fields[0].key)
	}
	get("vault@" + folder)
	if _, err := s.execute(actionRequest{Action: "vault_delete", Target: folder, desk: true}); err == nil {
		t.Fatal("удалена полная папка")
	}
	id := add("login", "Работа", "", "password")
	token := "sema_d_" + strings.Repeat("x1", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	for _, owner := range []bool{false, true} {
		r := httptest.NewRequest("POST", "/api/desk/vault/field", strings.NewReader(`{"target":"`+id+`:password"}`))
		r.RemoteAddr = "127.0.0.1:8000"
		if owner {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		screen := httptest.NewRecorder()
		if s.allowScreen(screen, r, "vault@"+id) != owner || screen.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("доступ к хранилищу")
		}
		s.handleVaultField(w, r)
		if owner && (w.Code != 200 || w.Body.String() != "sensitive-value" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("копирование", w.Code)
		}
		if !owner && w.Code != 403 {
			t.Fatal("копирование без Desk")
		}
	}
	get("vault")
	if _, err := s.execute(actionRequest{Action: "vault_delete", Target: id, desk: true}); err != nil {
		t.Fatal(err)
	}
}
