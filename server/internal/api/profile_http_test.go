package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/ca"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const profileFixtureAgent = "machine"

func profileCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Use the same relay stand as the inter-process federation test. In the
// server-only test run, only the packet carrier is replaced by Receive.
func profilePair(t *testing.T, desk, host *Server) (store.FedNode, store.FedNode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	a, b := desk.eng.Federation(), host.eng.Federation()
	const agent = profileFixtureAgent
	binary := os.Getenv("SEMA_AGENT_TEST_BINARY")
	for i, server := range []*Server{desk, host} {
		st := server.eng.Store()
		profileCheck(t, st.SaveSetting(engine.FederationEnabled, "true"))
		if binary == "" {
			profileCheck(t, st.SaveSecret(&store.Secret{Name: "agents:root-cert", Kind: store.SecretOther}, fmt.Sprintf("test root %d", i)))
			profileCheck(t, st.SaveAgent(&store.Agent{Name: agent, State: store.AgentOK,
				Fingerprint: "fixture", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
			server.eng.Federation().Online = func(string) bool { return true }
		}
	}
	if binary == "" {
		a.Relay = func(ctx context.Context, _ string, p store.Packet) (store.Packet, error) {
			return b.Receive(ctx, agent, p)
		}
		b.Relay = func(ctx context.Context, _ string, p store.Packet) (store.Packet, error) {
			return a.Receive(ctx, agent, p)
		}
	} else {
		other, _ := testServer(t)
		startProfileAgent(t, ctx, binary, agent, desk, host, other)
	}
	d, err := a.Identity()
	profileCheck(t, err)
	h, err := b.Identity()
	profileCheck(t, err)
	group, err := a.NewGroup("fixture")
	profileCheck(t, err)
	code, err := a.Invite(agent, group, time.Minute)
	profileCheck(t, err)
	_, err = b.Join(ctx, agent, code)
	profileCheck(t, err)
	profileCheck(t, a.Confirm(ctx, h.ID, h.Fingerprint()))
	profileCheck(t, b.Confirm(ctx, d.ID, d.Fingerprint()))
	return d, h
}

func startProfileAgent(t *testing.T, ctx context.Context, binary, agent string, servers ...*Server) {
	t.Helper()
	home := t.TempDir()
	for i, s := range servers {
		dir := home
		if i > 0 {
			dir = filepath.Join(home, "semas", "node-"+strconv.Itoa(i)+".test")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		profileCheck(t, err)
		addr := ln.Addr().String()
		profileCheck(t, ln.Close())
		profileCheck(t, s.eng.Store().SetSetting("agents.listen", addr))
		profileCheck(t, s.eng.Store().SaveSetting(engine.FederationEnabled, "true"))
		code, err := s.eng.NewInvite(agent, engine.RoleResident)
		profileCheck(t, err)
		key, pub, err := ca.NewKey()
		profileCheck(t, err)
		cert, root, _, err := s.eng.Enroll(code, pub, []string{"обмен"})
		profileCheck(t, err)
		profileCheck(t, s.eng.AllowAgent(agent, "обмен", true))
		wire, err := json.Marshal(map[string]string{"провод": addr})
		profileCheck(t, err)
		profileCheck(t, os.MkdirAll(dir, 0700))
		for name, value := range map[string]string{
			"root.pem": root, "cert.pem": cert, "key.pem": key, "name": agent, "sema.json": string(wire),
		} {
			profileCheck(t, os.WriteFile(filepath.Join(dir, name), []byte(value), 0600))
		}
		go func() { _ = s.eng.ServeAgents(ctx) }()
	}
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestFederationRelayProcess$", "-test.v")
	cmd.Env = append(os.Environ(), "SEMA_FED_TEST_HOME="+home)
	done := make(chan error, 1)
	logfile, err := os.Create(filepath.Join(home, "agent.log"))
	profileCheck(t, err)
	cmd.Stdout, cmd.Stderr = logfile, logfile
	profileCheck(t, cmd.Start())
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(home, "stop"), []byte("ok"), 0600)
		select {
		case err := <-done:
			if err != nil && ctx.Err() == nil {
				data, _ := os.ReadFile(logfile.Name())
				t.Errorf("agent: %v\n%s", err, data)
			}
		case <-ctx.Done():
			_ = cmd.Process.Kill()
		}
		_ = logfile.Close()
	})
	for {
		if _, err := os.Stat(filepath.Join(home, "connected")); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			data, _ := os.ReadFile(logfile.Name())
			t.Fatalf("agent did not connect: %s", data)
		case <-time.After(15 * time.Millisecond):
		}
	}
}

func TestProfileDesktopAcrossFederation(t *testing.T) {
	desk, local := testServer(t)
	host, remote := testServer(t)
	local.SetSourceDesk(true)
	remote.SetSourceDesk(false)
	profileCheck(t, local.SetSetting(auth.SettingLocalOpen, "false"))
	const token = "desktop-test-token-with-sufficient-length"
	t.Setenv(auth.DeskTokenEnv, token)
	_, err := auth.TakeDeskToken()
	profileCheck(t, err)
	t.Cleanup(func() { _, _ = auth.TakeDeskToken() })
	_ = host.Handler()
	handler := desk.Handler()
	desktopID, hostID := profilePair(t, desk, host)
	ctx := t.Context()
	if desk.eng.SelectProfile(ctx, hostID.ID) == nil {
		t.Fatal("paired server accepted without profile grant")
	}
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, desk.eng.SelectProfile(ctx, hostID.ID))
	request := func(ctx context.Context, method, path, peer, bearer, contentType string, body io.Reader) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, path, body)
		r.Host = "localhost"
		r.RemoteAddr = "127.0.0.1:1250"
		r.Header.Set("X-Sema-Layout", "desk")
		r.Header.Set(profilePeerHeader, peer)
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	checkHTTP := func(w *httptest.ResponseRecorder, status int, peer string) {
		t.Helper()
		if w.Code != status || w.Header().Get(profilePeerHeader) != peer {
			t.Fatalf("HTTP %d, profile %q, want %d %q: %.1024s", w.Code, w.Header().Get(profilePeerHeader), status, peer, w.Body.String())
		}
	}
	hostPeer := hostID.ID
	pageID := strings.Repeat("W", 26)
	wikiBody, _ := largeWikiScreenshot(t)
	wikiSave, err := json.Marshal(actionRequest{
		Action: "desk_wiki_save", Target: pageID + "~0", Screen: wikiScreen + ":new",
		Params: map[string]string{"title": "Снимок", "body": wikiBody},
	})
	profileCheck(t, err)
	for _, response := range []*httptest.ResponseRecorder{
		request(ctx, "POST", "/api/action", hostPeer, token, "application/json", bytes.NewReader(wikiSave)),
		request(ctx, "GET", "/api/ui?screen="+url.QueryEscape(wikiScreen+":view:"+pageID), hostPeer, token, "", nil),
	} {
		checkHTTP(response, http.StatusOK, hostPeer)
		var doc Document
		profileCheck(t, json.Unmarshal(response.Body.Bytes(), &doc))
		if doc.Wiki == nil || doc.Wiki.Current.Body != wikiBody {
			t.Fatal("Профиль не вернул страницу со снимком без потерь")
		}
	}
	list := request(ctx, "GET", "/api/ui?screen="+url.QueryEscape(wikiScreen)+"&search="+url.QueryEscape("Снимок"), hostPeer, token, "", nil)
	checkHTTP(list, http.StatusOK, hostPeer)
	var wikiList Document
	profileCheck(t, json.Unmarshal(list.Body.Bytes(), &wikiList))
	if len(wikiList.Components) != 2 || len(wikiList.Components[1].Children) != 1 {
		t.Fatal("Профиль не вернул статью по поиску")
	}
	row := wikiList.Components[1].Children[0]
	if row.Subtitle != "Снимок" || len(row.Actions) != 2 || row.Actions[0].Action != "$goto" ||
		row.Actions[1].Action != "desk_wiki_delete" || row.Actions[1].Confirm == "" {
		t.Fatal("Профиль не вернул навигацию и подтверждаемое удаление статьи")
	}
	newChat := `{"action":"new_chat","screen":"chats"}`
	checkHTTP(request(ctx, "GET", "/api/ui?screen=inbox", hostPeer, "invalid", "", nil), 401, "")
	checkHTTP(request(ctx, "GET", "/api/ui?screen=inbox", hostPeer, token, "", nil), 200, hostPeer)
	checkHTTP(request(ctx, "GET", "/api/ui?screen=settings%3Aagents%7Espace-profile", "local", token, "", nil), 200, hostPeer)
	checkHTTP(request(ctx, "POST", "/api/action", "local", token, "application/json", strings.NewReader(newChat)), 503, hostPeer)
	for _, path := range []string{
		"/api/ui?screen=vault", "/api/ui?screen=settings%3Asecrets", "/api/ui?screen=settings%3Adevices",
		"/api/agents/enroll", "/api/desk/vault/field",
	} {
		checkHTTP(request(ctx, "GET", path, hostPeer, token, "", nil), 403, hostPeer)
	}
	checkHTTP(request(ctx, "PUT", "/api/desk/agenda", hostPeer, token, "application/json", strings.NewReader("{}")), 403, hostPeer)
	checkHTTP(request(ctx, "POST", "/api/action", hostPeer, token, "application/json",
		strings.NewReader(`{"action":"space_profile_allow","screen":"chats"}`)), 403, hostPeer)

	// Счётчик встроенного узла идёт через тот же профиль, что и экран.
	// При реальном вводе агента сервер создаёт служебную запись, которой
	// нет у подменного транспорта. Закрываем только эту запись стенда.
	remote.CloseNotificationByKey("agent:"+profileFixtureAgent, store.NotifyDone, "test")
	_, err = local.PutNotification(&store.Notification{Key: "count-local", Title: "LOCAL", Source: "core"})
	profileCheck(t, err)
	for i := range 3 {
		_, err = remote.PutNotification(&store.Notification{Key: fmt.Sprintf("count-remote-%d", i), Title: "REMOTE", Source: "core"})
		profileCheck(t, err)
	}
	if count, err := desk.profileDeskNotifyCount(ctx, hostPeer); err != nil || count != 3 {
		t.Fatalf("delegated notification count = %d, %v", count, err)
	}
	for i := range 3 {
		remote.CloseNotificationByKey(fmt.Sprintf("count-remote-%d", i), store.NotifyDone, "test")
	}
	if count, err := desk.profileDeskNotifyCount(ctx, hostPeer); err != nil || count != 0 {
		t.Fatalf("delegated empty notification count = %d, %v", count, err)
	}

	profileCheck(t, remote.CreatePersonalProject("ops", "OpenSpec"))
	key := strings.Repeat("a", 64)
	link := fmt.Sprintf(`{"project":"ops","key":%q,"operation":"link","title":"OpenSpec · 1.1 · Проверить план"}`, key)
	taskID := "openspec-" + key
	for range 2 {
		w := request(ctx, "POST", openSpecTaskPath, hostPeer, token, "application/json", strings.NewReader(link))
		checkHTTP(w, http.StatusOK, hostPeer)
		var task struct{ ID string }
		profileCheck(t, json.Unmarshal(w.Body.Bytes(), &task))
		if task.ID != taskID {
			t.Fatalf("unexpected task ID: %q", task.ID)
		}
	}
	checkHTTP(request(ctx, "POST", openSpecTaskPath, hostPeer, token, "application/json",
		strings.NewReader(strings.TrimSuffix(link, "}")+`,"repo":"/private/path"}`)), http.StatusForbidden, hostPeer)
	checkHTTP(request(ctx, "POST", openSpecTaskPath, "local", token, "application/json", strings.NewReader(link)), http.StatusServiceUnavailable, hostPeer)
	task, err := remote.PersonalTask(taskID)
	profileCheck(t, err)
	if task.Title != "OpenSpec · 1.1 · Проверить план" || task.Project != "ops" || task.Done {
		t.Fatalf("unexpected linked task: %+v", task)
	}
	task.Title = "Уточнённое название"
	profileCheck(t, remote.SavePersonalTask(task))
	checkHTTP(request(ctx, "POST", openSpecTaskPath, hostPeer, token, "application/json", strings.NewReader(link)), http.StatusOK, hostPeer)
	finish := fmt.Sprintf(`{"project":"ops","key":%q,"operation":"finish"}`, key)
	for range 2 {
		checkHTTP(request(ctx, "POST", openSpecTaskPath, hostPeer, token, "application/json", strings.NewReader(finish)), http.StatusOK, hostPeer)
	}
	task, err = remote.PersonalTask(taskID)
	profileCheck(t, err)
	if task.Title != "Уточнённое название" || !task.Done {
		t.Fatalf("retry changed task contents or did not finish: %+v", task)
	}
	if _, err := local.PersonalTask(taskID); err == nil {
		t.Fatal("OpenSpec task leaked into local profile")
	}

	// A malicious paired caller can speak profile.ui directly. The receiver
	// independently refuses the route before creating a Desktop identity.
	for _, path := range []string{"/api/ui?screen=vault", "/api/workspaces/v1/self", "/api/ui?screen=settings%3Aagents%7Esync"} {
		raw, err := packProfileHTTP(profileHTTPRequest{Method: "GET", URI: path}, nil)
		profileCheck(t, err)
		raw, err = desk.eng.RequestProfileHTTP(ctx, hostPeer, raw)
		profileCheck(t, err)
		var reply profileHTTPResponse
		_, err = unpackProfileHTTP(raw, &reply)
		profileCheck(t, err)
		if reply.Status != 403 {
			t.Fatalf("backend accepted forbidden %s: %d", path, reply.Status)
		}
	}
	file := bytes.Repeat([]byte{0, 0xff, 0xa5, '\n'}, 23000)
	var form bytes.Buffer
	upload := multipart.NewWriter(&form)
	field, err := upload.CreateFormFile("file", "fixture.bin")
	profileCheck(t, err)
	_, err = field.Write(file)
	profileCheck(t, err)
	profileCheck(t, upload.Close())
	w := request(ctx, "POST", "/api/files", hostPeer, token, upload.FormDataContentType(), &form)
	checkHTTP(w, 200, hostPeer)
	var attached struct{ ID int64 }
	profileCheck(t, json.Unmarshal(w.Body.Bytes(), &attached))
	if attached.ID < 1 {
		t.Fatal("upload did not return attachment ID")
	}
	w = request(ctx, "GET", fmt.Sprintf("/api/files/%d", attached.ID), hostPeer, token, "", nil)
	checkHTTP(w, 200, hostPeer)
	if !bytes.Equal(w.Body.Bytes(), file) || w.Header().Get("Content-Disposition") == "" {
		t.Fatal("multipart round trip changed file or disposition")
	}
	if _, err := local.AttachmentByID(attached.ID); err == nil {
		t.Fatal("remote upload modified local database")
	}

	f := desk.eng.Federation()
	relay := f.Relay
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	f.Relay = func(ctx context.Context, agent string, p store.Packet) (store.Packet, error) {
		if ctx.Err() == nil {
			t.Error("cancelled request reached relay")
		}
		return store.Packet{}, ctx.Err()
	}
	request(cancelled, "POST", "/api/action", hostPeer, token, "application/json", strings.NewReader(newChat))
	if desk.eng.RemoteProfilePeer() != hostPeer {
		t.Fatal("cancelled HTTP request deactivated profile")
	}

	// Lose a reply after the host has executed the write. It must not be
	// repeated locally, even if a pending request still names the old host.
	localBefore, err := local.Chats()
	profileCheck(t, err)
	remoteBefore, err := remote.Chats()
	profileCheck(t, err)
	f.Relay = func(ctx context.Context, agent string, p store.Packet) (store.Packet, error) {
		_, err := relay(ctx, agent, p)
		profileCheck(t, err)
		return store.Packet{}, errors.New("profile reply lost")
	}
	w = request(ctx, "POST", "/api/action", hostPeer, token, "application/json", strings.NewReader(newChat))
	checkHTTP(w, 503, "local")
	if w.Header().Get(profileResetHeader) != "1" {
		t.Fatal("missing profile reset header")
	}
	checkHTTP(request(ctx, "POST", "/api/action", hostPeer, token, "application/json", strings.NewReader(newChat)), 503, "local")
	localAfter, err := local.Chats()
	profileCheck(t, err)
	remoteAfter, err := remote.Chats()
	profileCheck(t, err)
	if len(localAfter) != len(localBefore) || len(remoteAfter) != len(remoteBefore)+1 {
		t.Fatalf("write execution counts: local %d -> %d, remote %d -> %d", len(localBefore), len(localAfter), len(remoteBefore), len(remoteAfter))
	}
	f.Relay = relay
	profileCheck(t, desk.eng.SelectProfile(ctx, hostPeer))
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, false))
	checkHTTP(request(ctx, "GET", "/api/ui?screen=inbox", hostPeer, token, "", nil), 503, "local")
}

func TestProfileRoutePolicy(t *testing.T) {
	for _, path := range []string{
		"/api/ui?screen=tasks%3Apersonal%7Ewiki",
		"/api/ui?screen=tasks%3Apersonal%7Ehub%3Afiles%40abc",
		"/api/ui?screen=calendar%3Aevent%7Eews-id",
		"/api/ui?screen=mail-client%3Areceived%7E0%7E2%7Eaccount",
		"/api/ui?screen=chat%3A42&filter=latest&search=hello&limit=10",
		"/api/mail-incoming/fixture/files/3?part=fixture",
	} {
		u, err := url.ParseRequestURI(path)
		profileCheck(t, err)
		if !profileAllowed(http.MethodGet, u, nil) {
			t.Errorf("rejected regular Desktop route %s", path)
		}
	}
	for _, path := range []string{
		"https://outside.test/api/ui", "//outside.test/api/ui", "/api/ui?screen=files&token=secret",
		"/api/ui?screen=files&screen=vault", "/api/ui?screen=settings%3Aaccess",
		"/api/files/%2F..%2Fauth", "/api/files/../health", "/api/files/1/anything",
	} {
		u, err := url.ParseRequestURI(path)
		profileCheck(t, err)
		if profileAllowed(http.MethodGet, u, nil) {
			t.Errorf("allowed unsafe Desktop route %s", path)
		}
	}
}

func TestProfileWithoutModelKeepsRequestedScreen(t *testing.T) {
	s, _ := testServer(t)
	profileCheck(t, s.eng.RemoveModel("тестовая"))
	if mail, model := s.eng.Configured(); !mail || model {
		t.Fatal("expected mailbox without a model")
	}
	chat, err := s.chatsActions(actionRequest{Action: "new_chat"})
	profileCheck(t, err)
	handler := s.Handler()
	for _, screen := range []string{"ask", "chats", chat, "files", "inbox"} {
		r := httptest.NewRequestWithContext(auth.WithProfilePeer(t.Context(), "paired"), "GET", "/api/ui?screen="+url.QueryEscape(screen), nil)
		r.Header.Set("X-Sema-Layout", "desk")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", screen, w.Code, w.Body.String())
		}
		var doc Document
		profileCheck(t, json.Unmarshal(w.Body.Bytes(), &doc))
		if doc.Active == "setup" || strings.Contains(w.Body.String(), "settings:models~providers") {
			t.Errorf("%s: delegated user sent to provider setup", screen)
		}
		if screen == chat && (doc.Composer != nil || !strings.Contains(w.Body.String(), "на сервере")) {
			t.Error("chat must explain missing server model")
		}
	}
}
