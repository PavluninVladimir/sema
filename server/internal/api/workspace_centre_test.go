package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Вход в пространство доступен до входа в установку, данные — только
// по пропуску. Обычный токен UI не заменяет членство и наоборот.
func TestWorkspaceCentrePermissions(t *testing.T) {
	s, st := indexFix(t, 20)
	owner, err := st.AddToken("owner", []string{"all", "ui", "actions"})
	sdCheck(t, err)
	viewer, err := st.AddToken("reader", []string{"ui"})
	sdCheck(t, err)
	var membership string
	sdCheck(t, st.InitWorkspaceOwner(func(v string) error { membership = v; return nil }))
	get := func(path, key string, status int) string {
		t.Helper()
		w := doRequest(s, "GET", path, "", "203.0.113.8:443", key)
		if w.Code != status {
			t.Fatalf("%s: получен %d, ожидали %d", path, w.Code, status)
		}
		return w.Body.String()
	}
	for _, path := range []string{"/workspace.html", "/workspace.js"} {
		body := get(path, "", http.StatusOK)
		if len(body) < 16 || strings.Contains(body, owner) || strings.Contains(body, membership) || strings.Contains(body, "__СБОРКА__") {
			t.Fatalf("некорректная публичная оболочка %s", path)
		}
	}
	if strings.Count(get("/", "", 200), "centre-template") != 1 {
		t.Fatal("панель должна быть в оболочке один раз")
	}
	for _, screen := range []string{"ask", "tasks", "settings", "health", "files"} {
		page := get("/ui?screen="+screen, owner, 200)
		if strings.Count(page, "data-centre-open") != 1 || strings.Contains(page, "centre-template") {
			t.Errorf("%s: потеряна общая точка входа", screen)
		}
	}
	get("/api/ui?screen=settings", membership, 403)
	get("/api/ui?screen="+accessScreen, viewer, 403)
	get("/api/workspaces/v1/self", owner, 403)
	for _, key := range []string{owner, viewer} {
		var doc Document
		sdCheck(t, json.Unmarshal([]byte(get("/api/ui?screen=settings", key, 200)), &doc))
		catalog := false
		found := false
		var check func(Component)
		check = func(c Component) {
			for _, a := range c.Actions {
				if a.Action == "$goto" && adminSettingsScreen(a.Target) {
					found = true
				}
			}
			for _, child := range c.Children {
				check(child)
			}
		}
		for _, c := range doc.Components {
			if c.ID == "settings-catalog" {
				catalog = true
				check(c)
			}
		}
		if !catalog || found != (key == owner) {
			t.Fatal("каталог не соответствует правам")
		}
	}
}
