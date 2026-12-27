package api

import (
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestWorkspaceModelsAcrossServers(t *testing.T) {
	c := sdRead(t)
	nodes := sdStart(t, c)
	for _, id := range []string{"A", "B"} {
		n := nodes[id]
		space := wsIdentity(t, n, n.Owner).Workspace
		token := wsIssue(t, n, space, `{"account":"alex","role":"member"}`)
		path := wsRoot + space + "/models"
		offer := fmt.Sprintf(`{"account":"alex","models":[{"profile":"Разработка","label":"Помощник %s","model":%q}]}`, id, c.Model)
		wsRequest(t, n.URL, token, "PUT", path, offer, 403)
		wsRequest(t, n.URL, n.Owner, "PUT", path, offer, 204)
		raw := wsRequest(t, n.URL, token, "GET", path, "", 200)
		if strings.TrimSpace(raw) != fmt.Sprintf(`[{"profile":"Разработка","label":"Помощник %s","trusted":false}]`, id) {
			t.Fatalf("каталог %s содержит лишние поля или другую выдачу", id)
		}
		wsRequest(t, n.URL, token, "GET", wsRoot+wsIdentity(t, nodes["L"], nodes["L"].Owner).Workspace+"/models", "", 403)
		wsRequest(t, n.URL, n.Owner, "PUT", path, `{"account":"alex","models":[]}`, 204)
		if strings.TrimSpace(wsRequest(t, n.URL, token, "GET", path, "", 200)) != "[]" {
			t.Fatal("не применён отзыв")
		}
	}
	// При одинаковых именах запрос идёт в приёмник A. Каждый дочерний
	// процесс независимо сверяет фактические вызовы и свой журнал.
	a := nodes["A"]
	a.request(t, a.Token, "/do", false, url.Values{"action": {"check_model"}, "target": {c.Model}, "screen": {"settings:models~list"}}, 200)
	a.Calls = 1
}

func TestWorkspaceModelsRejectChangedDeployment(t *testing.T) {
	c := sdRead(t)
	n, r, space := wsSearchNode(t)
	path := wsRoot + space + "/models"
	grant := `{"account":"alex","role":"member"}`
	key := wsIssue(t, r, space, grant)
	read := func() string { return strings.TrimSpace(wsRequest(t, n.URL, key, "GET", path, "", 200)) }
	if read() != "[]" {
		t.Fatal("модели видны до назначения")
	}
	body := fmt.Sprintf(`{"account":"alex","models":[{"profile":"Код","label":"Сборка","model":%q},{"profile":"Анализ","label":"Прогноз","model":%q}]}`, c.Model, c.T33.Remove)
	put := func(v string, status int) { wsRequest(t, n.URL, n.Owner, "PUT", path, v, status) }
	put(body, 204)
	before := read()
	if !strings.Contains(before, "Сборка") || !strings.Contains(before, "Прогноз") {
		t.Fatal("нет двух профилей")
	}
	for _, bad := range []string{strings.Replace(body, c.T33.Remove, "unknown", 1), strings.Replace(body, "Прогноз", "https://example.org", 1), `{"account":"alex"}`, `{"account":"alex","models":null}`} {
		put(bad, 403)
		if read() != before {
			t.Fatal("неполная замена при ошибке")
		}
	}
	put(strings.Replace(body, `"model":`, `"trusted":true,"model":`, 1), 400)
	sdCheck(t, n.eng.SetModelTrust(c.Model, true))
	if data := read(); strings.Contains(data, "Сборка") || !strings.Contains(data, "Прогноз") {
		t.Fatal("изменение доверия не изолировано")
	}
	// Изменение доверия не меняет ревизию выдачи. При выборе оставшегося
	// профиля клиенту нужен тот же список, по которому проверялось изменение.
	edit := `{"schema":1,"scope":"member","changes":[{"key":"models.first_profile","expected":1,"value":"Анализ"}]}`
	reply := wsRequest(t, n.URL, key, "PUT", wsRoot+space+"/settings?include=models", edit, 200)
	var saved struct {
		Items  []store.WorkspaceSetting
		Models []engine.WorkspaceModelView
	}
	sdCheck(t, json.Unmarshal([]byte(reply), &saved))
	if len(saved.Items) != 1 || len(saved.Models) != 1 || saved.Models[0].Label != "Прогноз" || strings.Contains(reply, "Сборка") {
		t.Fatal("форма не вернула актуальные модели после изменения доверия")
	}
	put(body, 204)
	if !strings.Contains(read(), `"trusted":true`) {
		t.Fatal("не учтено повторное подтверждение")
	}
	sdCheck(t, n.eng.RemoveModel(c.Model))
	var attempts atomic.Int64
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	sdCheck(t, n.eng.AddModel(engine.ModelConf{Name: c.Model, Type: "openai", BaseURL: down.URL + "/v1", Model: c.Model, Trusted: true}))
	if strings.Contains(read(), "Сборка") {
		t.Fatal("прежняя выдача открыла заменённый адрес")
	}
	if _, err := n.eng.CheckModel(t.Context(), c.Model); err == nil || attempts.Load() == 0 || n.calls.Load() != 0 {
		t.Fatal("нет отказа либо использован другой адрес")
	}
	old := key
	key = wsIssue(t, r, space, grant)
	wsRequest(t, r.URL, old, "GET", path, "", 401)
	if read() != "[]" {
		t.Fatal("повторная выдача вернула прежний каталог")
	}
}

func TestWorkspaceModelsMemberOrderT44(t *testing.T) {
	c := sdRead(t)
	n, r, space := wsSearchNode(t)
	base := wsRoot + space
	issue := func(account string) string {
		token := wsIssue(t, r, space, fmt.Sprintf(`{"account":%q,"role":"member"}`, account))
		body := fmt.Sprintf(`{"account":%q,"models":[{"profile":"Разработка","label":"Сборка","model":%q},{"profile":"Анализ","label":"Отчёт","model":%q}]}`, account, c.Model, c.T33.Remove)
		wsRequest(t, n.URL, r.Owner, "PUT", base+"/models", body, 204)
		return token
	}
	a, b := issue("alex"), issue("bob")
	get := func(key, source, profile string, revision int) {
		raw := wsRequest(t, n.URL, key, "GET", base+"/settings?scope=member", "", 200)
		var form struct{ Items []store.WorkspaceSetting }
		sdCheck(t, json.Unmarshal([]byte(raw), &form))
		if len(form.Items) != 1 {
			t.Fatalf("выдано чужих параметров %d", len(form.Items))
		}
		f := form.Items[0]
		if f.Source != source || f.Effective == nil || *f.Effective != profile || f.Revision != int64(revision) || f.Defined != (source == "member") || f.Scope != "member" || f.Key != store.FirstProfileKey {
			t.Fatalf("неверное предпочтение %+v", f)
		}
		var catalog []engine.WorkspaceModelView
		sdCheck(t, json.Unmarshal([]byte(wsRequest(t, n.URL, key, "GET", base+"/models", "", 200)), &catalog))
		if len(catalog) != 2 || catalog[0].Profile != profile {
			t.Fatalf("порядок не применён %v", catalog)
		}
	}
	get(a, "workspace", "Разработка", 1)
	edit := `{"schema":1,"scope":"member","changes":[{"key":"models.first_profile","expected":1,"value":"Анализ"}]}`
	wsRequest(t, n.URL, a, "POST", base+"/settings/check", edit, 200)
	get(a, "workspace", "Разработка", 1)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", strings.Replace(edit, "Анализ", "Другая компания", 1), 400)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", edit, 200)
	get(a, "member", "Анализ", 2)
	get(b, "workspace", "Разработка", 1)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", edit, 409)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", `{"schema":1,"scope":"instance","changes":[{"key":"chats.nudge_max","expected":0,"value":"2"}]}`, 403)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", `{"schema":1,"scope":"member","changes":[{"key":"models.first_profile","expected":2,"reset":true}]}`, 200)
	get(a, "workspace", "Разработка", 3)
	wsRequest(t, n.URL, r.Owner, "PUT", base+"/models", `{"account":"alex","models":[]}`, 204)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", strings.Replace(edit, `"expected":1`, `"expected":3`, 1), 409)
	wsRequest(t, n.URL, a, "PUT", base+"/settings", strings.Replace(edit, `"expected":1`, `"expected":4`, 1), 400)
	get(b, "workspace", "Разработка", 1)
}
