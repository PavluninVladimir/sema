package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestLocalSecretsDuringRemoteProfile(t *testing.T) {
	desk, local := testServer(t)
	host, remote := testServer(t)
	local.SetSourceDesk(true)
	const token = "local-vault-test-token-with-sufficient-length"
	t.Setenv(auth.DeskTokenEnv, token)
	_, err := auth.TakeDeskToken()
	profileCheck(t, err)
	t.Cleanup(func() { _, _ = auth.TakeDeskToken() })
	_ = host.Handler()
	handler := desk.Handler()
	desktopID, hostID := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, desk.eng.SelectProfile(t.Context(), hostID.ID))

	const password = "test-only-vault-password"
	record, err := local.AddPersonalItem(store.PersonalItem{
		Kind: "login", Title: "Local vault record", Fields: map[string]string{"password": password},
	})
	profileCheck(t, err)
	profileCheck(t, local.CreatePersonalProject("test", "Local project"))
	profileCheck(t, remote.CreatePersonalProject("test", "Remote project"))
	profileCheck(t, local.SaveSecret(&store.Secret{Name: "other-password", Kind: store.SecretPassword}, password))

	request := func(method, path, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "localhost"
		r.RemoteAddr = "127.0.0.1:1250"
		r.Header.Set("X-Sema-Layout", "desk")
		r.Header.Set(profilePeerHeader, "local")
		r.Header.Set(localSecretsHeader, "1")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		if edit != nil {
			edit(r)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	checkLocal := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusOK || w.Header().Get(profilePeerHeader) != "local" ||
			w.Header().Get(profileResetHeader) != "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("local HTTP %d: %v", w.Code, w.Header())
		}
	}
	screenPath := func(screen string) string { return "/api/ui?screen=" + url.QueryEscape(screen) }
	choose := projectSecretsScreen + ":choose@test"
	list := projectSecretsScreen + "@test"
	for _, screen := range []string{"vault", "vault@" + record, secretsScreen, secretsScreen + "@other-password", choose} {
		w := request("GET", screenPath(screen), "", nil)
		checkLocal(w)
		if strings.Contains(w.Body.String(), password) {
			t.Fatalf("vault field exposed in %s", screen)
		}
	}
	link := func(op, screen, id string) string {
		t.Helper()
		body, err := json.Marshal(actionRequest{Action: op, Screen: screen, Target: id})
		profileCheck(t, err)
		return string(body)
	}
	checkLocal(request("POST", "/api/action", link("knowledge_project_secret_link", choose, record), nil))
	linked, err := local.ProjectSecrets("test", true)
	profileCheck(t, err)
	remoteLinks, err := remote.ProjectSecrets("test", true)
	profileCheck(t, err)
	if len(linked) != 1 || linked[0].ID != record || len(remoteLinks) != 0 {
		t.Fatal("secret linked in wrong profile")
	}
	checkLocal(request("POST", "/api/action", link("knowledge_project_secret_unlink", list, record), nil))
	create := projectSecretCreateScreen + "@test"
	createdForm := request("GET", screenPath(create), "", nil)
	checkLocal(createdForm)
	var document Document
	profileCheck(t, json.Unmarshal(createdForm.Body.Bytes(), &document))
	form := docByID(&document, "project-secret-create")
	if document.Heading != "Local project" || form == nil || form.Submit == nil ||
		form.Submit.Action != projectSecretCreateAction || form.Submit.Target != "test" {
		t.Fatalf("unexpected local password form: %q", document.Heading)
	}
	params, err := json.Marshal(actionRequest{
		Action: projectSecretCreateAction, Screen: create, Target: "test",
		Params: map[string]string{"title": "New project password", "password": password},
	})
	profileCheck(t, err)
	created := request("POST", "/api/action", string(params), nil)
	checkLocal(created)
	if strings.Contains(created.Body.String(), password) {
		t.Fatal("created password exposed in project document")
	}
	projectItems, err := local.ProjectSecrets("test", true)
	profileCheck(t, err)
	if len(projectItems) != 1 || !projectItems[0].Personal || projectItems[0].Title != "New project password" {
		t.Fatal("password was not attached to the local project")
	}
	remoteLinks, err = remote.ProjectSecrets("test", true)
	profileCheck(t, err)
	if len(remoteLinks) != 0 {
		t.Fatal("created password was sent to the remote profile")
	}
	createdField, err := json.Marshal(map[string]string{"target": projectItems[0].ID + ":password"})
	profileCheck(t, err)
	readCreated := request("POST", "/api/desk/vault/field", string(createdField), nil)
	checkLocal(readCreated)
	if readCreated.Body.String() != password {
		t.Fatal("created password did not round-trip")
	}
	const noteValue = "synthetic-project-note"
	noteID, err := local.AddPersonalItem(store.PersonalItem{Kind: "note", Title: "Project note", Fields: map[string]string{"body": noteValue}})
	profileCheck(t, err)
	profileCheck(t, local.SetProjectSecret("test", noteID, true))
	openNote := projectSecretRecordAddress("test", noteID, "view")
	editNote := projectSecretRecordAddress("test", noteID, "edit")
	for _, screen := range []string{openNote, editNote} {
		w := request("GET", screenPath(screen), "", nil)
		checkLocal(w)
		if strings.Contains(w.Body.String(), noteValue) {
			t.Fatal("secret value exposed in document")
		}
	}
	var editDoc Document
	editedForm := request("GET", screenPath(editNote), "", nil)
	profileCheck(t, json.Unmarshal(editedForm.Body.Bytes(), &editDoc))
	secretForm := docByID(&editDoc, "project-secret-edit")
	if secretForm == nil || secretForm.Submit == nil || secretForm.Submit.Action != projectSecretUpdateAction {
		t.Fatal("missing protected editing form")
	}
	if len(secretForm.Actions) != 1 || secretForm.Actions[0].Action != "$project_secret_edit_value" || secretForm.Actions[0].Confirm == "" {
		t.Fatal("missing explicit local field unlock")
	}
	var version string
	for _, f := range secretForm.Fields {
		if f.Name == "version" {
			version = f.Value
		}
		if f.Name == "body" && (f.Type != "secure_multiline" || f.Value != "") {
			t.Fatal("note editor not protected")
		}
	}
	reveal := func(project string, edit func(*http.Request)) *httptest.ResponseRecorder {
		payload, err := json.Marshal(map[string]string{"target": noteID + ":body", "project": project})
		profileCheck(t, err)
		return request("POST", "/api/desk/vault/field", string(payload), edit)
	}
	shown := reveal("test", nil)
	checkLocal(shown)
	if shown.Body.String() != noteValue {
		t.Fatal("incorrect protected note field")
	}
	for _, rejected := range []*httptest.ResponseRecorder{
		reveal("other-project", nil),
		reveal("test", func(r *http.Request) {
			r.Header.Del(localSecretsHeader)
		}),
		request("GET", screenPath(openNote), "", func(r *http.Request) {
			r.Header.Del(localSecretsHeader)
			r.Header.Set(profilePeerHeader, hostID.ID)
		}),
	} {
		if rejected.Code < 400 || strings.Contains(rejected.Body.String(), noteValue) {
			t.Fatal("protected note escaped its project or local routing")
		}
	}
	post, err := json.Marshal(actionRequest{
		Action: projectSecretUpdateAction, Screen: editNote, Target: noteID,
		Params: map[string]string{"title": "Updated note", "body": "synthetic-note-changed",
			"version": version, "replace_by": "2028-07-14"},
	})
	profileCheck(t, err)
	updated := request("POST", "/api/action", string(post), nil)
	checkLocal(updated)
	if strings.Contains(updated.Body.String(), "synthetic-note-changed") {
		t.Fatal("updated value exposed in response")
	}
	var viewDoc Document
	profileCheck(t, json.Unmarshal(updated.Body.Bytes(), &viewDoc))
	if viewDoc.Screen != openNote || viewDoc.Heading != "Updated note" {
		t.Fatalf("did not return to same record: %q, %q", viewDoc.Screen, viewDoc.Heading)
	}
	if !strings.Contains(request("GET", screenPath(list), "", nil).Body.String(), "14.07.2028") {
		t.Fatal("project listing has no replacement date")
	}
	shown = reveal("test", nil)
	checkLocal(shown)
	if shown.Body.String() != "synthetic-note-changed" {
		t.Fatal("protected update did not persist")
	}
	if w := request("POST", "/api/action", string(post), nil); w.Code != http.StatusConflict {
		t.Fatalf("stale edit HTTP %d", w.Code)
	}
	field := `{"target":"` + record + `:password"}`
	w := request("POST", "/api/desk/vault/field", field, nil)
	checkLocal(w)
	if w.Body.String() != password {
		t.Fatal("wrong field")
	}

	for name, edit := range map[string]func(*http.Request){
		"absent header": func(r *http.Request) {
			r.Header.Del(localSecretsHeader)
		},
		"duplicate header": func(r *http.Request) {
			r.Header.Add(localSecretsHeader, "1")
		},
		"wrong profile": func(r *http.Request) {
			r.Header.Set(profilePeerHeader, hostID.ID)
		},
		"network": func(r *http.Request) {
			r.RemoteAddr = "192.168.10.1:1250"
		},
		"forwarded": func(r *http.Request) {
			r.Header.Set("X-Forwarded-For", "192.168.10.1")
		},
		"standard forwarded": func(r *http.Request) {
			r.Header.Set("Forwarded", "for=192.168.10.1")
		},
		"missing Desk identity": func(r *http.Request) {
			r.Header.Del("Authorization")
		},
		"cross-site": func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		},
		"delegated bypass": func(r *http.Request) {
			*r = *r.WithContext(auth.WithProfilePeer(r.Context(), hostID.ID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := request("POST", "/api/desk/vault/field", field, edit)
			if w.Code < 400 || strings.Contains(w.Body.String(), password) {
				t.Fatalf("copied local vault field: HTTP %d", w.Code)
			}
		})
	}
	for _, req := range [][3]string{
		{"GET", screenPath(hub + "summary@test"), ""},
		{"GET", screenPath("vault") + "&screen=tasks", ""},
		{"POST", "/api/action", link("vault_delete", "vault@"+record, "another-record")},
		{"POST", "/api/action", link("knowledge_project_secret_link", list, record)},
		{"POST", "/api/action", link(projectSecretCreateAction, create, "another-project")},
		{"POST", "/api/action", link(projectSecretCreateAction, list, "test")},
		{"POST", "/api/action", link("grant_pending_secret", secretsScreen, "secret")},
		{"POST", "/api/action", link("personal_delete", list, "test")},
		{"POST", "/api/action", link("space_profile_select", "settings", "")},
	} {
		if w := request(req[0], req[1], req[2], nil); w.Code != http.StatusForbidden {
			t.Fatalf("unrelated route %s %s: HTTP %d", req[0], req[1], w.Code)
		}
	}
	if desk.eng.RemoteProfilePeer() != hostID.ID {
		t.Fatal("local secret requests changed the selected profile")
	}
	if got := profileHeaders(http.Header{localSecretsHeader: {"1"}}, profileRequestHeaders); len(got) != 0 {
		t.Fatal("local header allowed in delegation envelope")
	}
}

func TestLocalSecretsActionAllowlist(t *testing.T) {
	for _, test := range []struct {
		action, screen, target string
		allowed                bool
	}{
		{"vault_add", "vault@new~note", "note", true},
		{"vault_add", "vault@new~note", "card", false},
		{"vault_delete", "vault@record", "record", true},
		{"add_secret", secretsScreen + "@new", "", true},
		{"save_secret_value", secretsScreen + "@token", "token", true},
		{"grant_secret", secretsScreen + "@token~grants", "module~token", true},
		{"rotate_key", secretsScreen + "~crypt", "", true},
		{"rotate_key", secretsScreen, "", false},
		{"delete_secret", "vault", "token", false},
		{"grant_pending_secret", secretsScreen, "token", false},
	} {
		body, err := json.Marshal(actionRequest{Action: test.action, Screen: test.screen, Target: test.target})
		profileCheck(t, err)
		if got := localSecretsAction(body); got != test.allowed {
			t.Errorf("%s on %s: got %t, want %t", test.action, test.screen, got, test.allowed)
		}
	}
}
