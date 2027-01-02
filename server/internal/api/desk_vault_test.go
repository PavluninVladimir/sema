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
	menu := get("vault@new")
	want := []string{"Логин", "Карта", "Личная информация", "Заметка", "Ключ SSH", "Папка"}
	var n int
	for _, row := range menu.Components {
		if row.Type != "row" {
			continue
		}
		if n >= len(want) || row.Title != want[n] || len(row.Actions) != 1 || row.Actions[0].Action != "$goto" {
			t.Fatalf("некорректная строка создания %d: %+v", n, row)
		}
		get(row.Actions[0].Target)
		n++
	}
	if n != len(want) {
		t.Fatalf("видно %d пунктов из %d", n, len(want))
	}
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

func TestDeskVaultSecretsNavigation(t *testing.T) {
	fx := secretsAgentsFix(t)
	s := fx.S
	page := func(screen, query string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", query, 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tc := range [][2]string{{settingsRoot, ""}, {settingsSecurity, ""}, {settingsRoot, "Microtik"}, {settingsRoot, "Ключи и секреты"}} {
		raw, _ := json.Marshal(page(tc[0], tc[1]).Components)
		if strings.Contains(string(raw), secretsScreen) {
			t.Errorf("старая ссылка в настройках %v", tc)
		}
	}
	home := page("vault", "")
	keys, err := fx.St.VaultSecrets()
	if err != nil || len(keys) == 0 {
		t.Fatal("нет тестовых секретов", err)
	}
	row := home.Components[0]
	if row.Subtitle != "Ключи и секреты" || row.Caption != plural(len(keys), "секрет", "секрета", "секретов") || len(row.Actions) != 1 || row.Actions[0].Target != secretsScreen {
		t.Fatalf("нет входа со счётчиком: %+v", row)
	}
	for _, addr := range []string{row.Actions[0].Target, entityAddr(secretsScreen, "ssh:Microtik", ""), secretsScreen + "~log"} {
		d := page(addr, "")
		if d.Active != "vault" || d.Storable || len(d.Components) == 0 || len(d.Components[0].Actions) != 1 || d.Components[0].Actions[0].Target != "vault" {
			t.Errorf("переход из %s", addr)
		}
	}
	web, err := s.buildScreen(settingsSecurity, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(web.Components)
	if !strings.Contains(string(raw), secretsScreen) {
		t.Error("потерян доступ вне Desk")
	}
}
