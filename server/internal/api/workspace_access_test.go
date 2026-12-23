package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

const wsRoot = "/api/workspaces/v1/"

func wsRequest(t *testing.T, server, token, method, path, body string, status int) string {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, server+path, strings.NewReader(body))
	sdCheck(t, err)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(r)
	sdCheck(t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	sdCheck(t, err)
	if res.StatusCode != status {
		t.Fatalf("%s %s: получен статус %d, ожидали %d", method, path, res.StatusCode, status)
	}
	if status == 200 && res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("ответ можно сохранить в общем кэше")
	}
	if token != "" && strings.Contains(string(data), token) {
		t.Fatal("ответ содержит исходный ключ")
	}
	return string(data)
}

func wsIdentity(t *testing.T, n *sdRemote, key string) workspace.Membership {
	t.Helper()
	var m workspace.Membership
	sdCheck(t, json.Unmarshal([]byte(wsRequest(t, n.URL, key, "GET", wsRoot+"self", "", 200)), &m))
	if m.Workspace == "" || m.Account == "" {
		t.Fatal("неполное членство")
	}
	return m
}

func wsIssue(t *testing.T, n *sdRemote, space, grant string) string {
	t.Helper()
	var issued struct{ Token string }
	sdCheck(t, json.Unmarshal([]byte(wsRequest(t, n.URL, n.Owner, "POST", wsRoot+space+"/members", grant, 200)), &issued))
	if issued.Token == "" {
		t.Fatal("нет нового пропуска")
	}
	return issued.Token
}

func TestWorkspaceAcrossServers(t *testing.T) {
	nodes := sdStart(t, sdRead(t))
	a, b := nodes["A"], nodes["B"]
	ownA, ownB := wsIdentity(t, a, a.Owner), wsIdentity(t, b, b.Owner)
	if ownA.Workspace == ownB.Workspace || ownA.Role != workspace.Owner || ownB.Role != workspace.Owner || a.FileID != b.FileID {
		t.Fatal("ожидались независимые владельцы и одинаковые номера файлов")
	}
	pathA, pathB := wsRoot+ownA.Workspace+"/", wsRoot+ownB.Workspace+"/"
	file := fmt.Sprintf("files/%d", a.FileID)
	grant := fmt.Sprintf(`{"account":"alex","role":"member","rules":[{"file":%d,"action":"view","effect":"allow"},{"file":%d,"action":"export","effect":"allow"},{"file":%d,"action":"model","effect":"ask"}]}`, a.FileID, a.FileID, a.FileID)
	keyA := wsIssue(t, a, ownA.Workspace, grant)
	keyB := wsIssue(t, b, ownB.Workspace, strings.Replace(grant, "member", "external", 1))
	if m, o := wsIdentity(t, a, keyA), wsIdentity(t, b, keyB); m.Account != o.Account || m.Role != workspace.Member || o.Role != workspace.External {
		t.Fatal("смешаны членства")
	}
	for _, p := range []struct {
		n         *sdRemote
		path, key string
		export    workspace.Effect
	}{{a, pathA, keyA, workspace.Allow}, {b, pathB, keyB, workspace.Deny}} {
		if wsRequest(t, p.n.URL, p.key, "GET", p.path+file, "", 200) != "Вложение "+p.n.Marker {
			t.Fatal("неверный источник")
		}
		for action, want := range map[string]workspace.Effect{"export": p.export, "edit": workspace.Deny} {
			var d workspace.Decision
			sdCheck(t, json.Unmarshal([]byte(wsRequest(t, p.n.URL, p.key, "POST", p.path+"decision", fmt.Sprintf(`{"file":%d,"action":%q}`, a.FileID, action), 200)), &d))
			if d.Effect != want || d.Reason == "" {
				t.Fatalf("решение для %s: %v", action, d)
			}
		}
	}
	wsRequest(t, b.URL, keyA, "GET", pathB+file, "", 401)
	wsRequest(t, a.URL, keyA, "GET", pathB+file, "", 403)
	wsRequest(t, a.URL, keyA, "GET", "/api/"+file, "", 403)
	wsRequest(t, a.URL, keyA, "GET", "/api/ui", "", 403)
	wsRequest(t, a.URL, a.Token, "GET", wsRoot+"self", "", 403)
	wsRequest(t, a.URL, a.Token, "GET", pathA+file, "", 403)
	wsRequest(t, a.URL, keyA, "POST", pathA+"members", grant, 403)
	wsRequest(t, a.URL, a.Owner, "POST", pathB+"members", grant, 403)
	for _, bad := range []string{strings.Replace(grant, "member", "owner", 1), strings.Replace(grant, "alex", "owner", 1), strings.Replace(grant, "allow", "unknown", 1), strings.Replace(grant, "member", "typo", 1), `{"account":"alex","role":"member","expires":"2001-01-01T00:00:00Z"}`} {
		wsRequest(t, a.URL, a.Owner, "POST", pathA+"members", bad, 403)
	}
	check := fmt.Sprintf(`{"file":%d,"action":"model"}`, a.FileID)
	if !strings.Contains(wsRequest(t, a.URL, keyA, "POST", pathA+"decision", check, 200), `"ask"`) {
		t.Fatal("пропало требование подтверждения")
	}
	wsRequest(t, a.URL, keyA, "POST", pathA+"decision", check[:len(check)-1]+`,"approved":true}`, 400)
	wsRequest(t, a.URL, keyA, "PUT", pathA+"blocks", `{"actions":[]}`, 403)
	wsRequest(t, a.URL, a.Owner, "PUT", pathA+"blocks", `{"actions":["view","model"]}`, 204)
	if !strings.Contains(wsRequest(t, a.URL, keyA, "POST", pathA+"decision", check, 200), `"deny"`) {
		t.Fatal("запрет не перекрыл запрос подтверждения")
	}
	wsRequest(t, a.URL, keyA, "GET", pathA+file, "", 403)
	wsRequest(t, a.URL, a.Owner, "PUT", pathA+"blocks", `{"actions":[]}`, 204)
	wsRequest(t, a.URL, keyA, "GET", pathA+file, "", 200)
	denied := wsIssue(t, a, ownA.Workspace, strings.Replace(grant, "allow", "ask", 1))
	wsRequest(t, a.URL, keyA, "GET", pathA+file, "", 401)
	wsRequest(t, a.URL, denied, "GET", pathA+file, "", 403)
	wsRequest(t, a.URL, a.Owner, "POST", pathA+"revoke", `{"account":"alex"}`, 204)
	wsRequest(t, a.URL, denied, "GET", wsRoot+"self", "", 401)
	wsRequest(t, b.URL, keyB, "GET", pathB+file, "", 200)
}

func TestWorkspaceLocalOpenIsNotMembership(t *testing.T) {
	c := sdRead(t)
	n := sdLocal(t, c, c.Spaces[0])
	sdCheck(t, n.st.SetSetting(auth.SettingLocalOpen, "true"))
	wsRequest(t, n.URL, "", "GET", wsRoot+"self", "", 403)
	var owner string
	sdCheck(t, n.st.InitWorkspaceOwner(func(v string) error { owner = v; return nil }))
	r := httptest.NewRequest("GET", wsRoot+"self", nil)
	r.RemoteAddr = "192.0.2.1:4242"
	r.Header.Set("Authorization", "Bearer "+owner)
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	n.srv.Config.Handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("нет TLS, получен %d", w.Code)
	}
}
