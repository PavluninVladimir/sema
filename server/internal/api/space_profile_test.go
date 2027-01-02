package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestSpaceProfileGrantFromDevicesWeb(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nodes := map[string]*store.Federation{}
	setup := func() (*Server, *store.Federation, store.FedNode) {
		s, st := testServer(t)
		_, err := s.eng.EnsureRoot()
		check(err)
		check(st.SaveAgent(&store.Agent{Name: "relay", State: store.AgentOK, Fingerprint: "local", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
		f := s.eng.Federation()
		f.Enabled = func() bool { return true }
		f.Online = func(string) bool { return true }
		n, err := f.Identity()
		check(err)
		nodes[n.Address] = f
		f.Relay = func(ctx context.Context, _ string, p store.Packet) (store.Packet, error) {
			return nodes[p.To].Receive(ctx, "relay", p)
		}
		return s, f, n
	}
	server, a, na := setup()
	_, b, nb := setup()
	group, err := a.NewGroup("test")
	check(err)
	code, err := a.Invite("relay", group, time.Minute)
	check(err)
	ctx := context.Background()
	_, err = b.Join(ctx, "relay", code)
	check(err)
	check(a.Confirm(ctx, nb.ID, nb.Fingerprint()))
	check(b.Confirm(ctx, na.ID, na.Fingerprint()))

	call := func(method, path string, fields url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := fromBrowser(method, path, fields.Encode(), "", true)
		req.RemoteAddr = "127.0.0.1:8080"
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		return w
	}
	page := func(action string) {
		t.Helper()
		w := call(http.MethodGet, "/ui?screen="+url.QueryEscape(devicesScreen), nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Доступ к профилю сервера") ||
			!strings.Contains(w.Body.String(), action) || !strings.Contains(w.Body.String(), "data-confirm=") {
			t.Fatalf("веб-экран не показал %s с подтверждением, HTTP %d", action, w.Code)
		}
	}
	page("space_profile_allow")
	fields := url.Values{"screen": {devicesScreen}, "action": {"space_profile_allow"}, "target": {nb.ID}}
	call(http.MethodPost, "/do", fields)
	if a.ProfileAllowed(nb.ID) {
		t.Fatal("право выдано без подтверждения")
	}
	if _, err := server.profileAccessAction(actionRequest{Action: "space_profile_allow", Screen: devicesScreen, Target: nb.ID,
		Params: map[string]string{"confirmed": "true"}}); err == nil {
		t.Fatal("право выдано посетителем")
	}
	fields.Set("confirmed", "true")
	if w := call(http.MethodPost, "/do", fields); w.Code != http.StatusOK || !a.ProfileAllowed(nb.ID) {
		t.Fatalf("веб-запрос не выдал право, HTTP %d: %s", w.Code, w.Body.String())
	}
	const area = "код:sema"
	check(server.eng.Store().SaveMemoryArea(&store.MemoryArea{Name: area, Title: "Сёма"}))
	page("space_profile_memory_allow")
	memory := url.Values{"screen": {devicesScreen}, "action": {"space_profile_memory_allow"}, "target": {nb.ID + ":" + area}}
	call(http.MethodPost, "/do", memory)
	scopes, err := a.GrantedProfileCodeMemory(ctx, nb.ID)
	check(err)
	if len(scopes) != 0 {
		t.Fatal("просмотр разрешён без подтверждения")
	}
	memory.Set("confirmed", "true")
	if w := call(http.MethodPost, "/do", memory); w.Code != http.StatusOK {
		t.Fatalf("выдача просмотра, HTTP %d", w.Code)
	}
	scopes, err = a.GrantedProfileCodeMemory(ctx, nb.ID)
	check(err)
	if len(scopes) != 1 || scopes[0] != area {
		t.Fatalf("неверный список областей: %v", scopes)
	}
	if a, ok := server.eng.Store().MemoryArea(area); !ok || a.Outbound {
		t.Fatal("просмотр изменил доступ для моделей")
	}
	page("space_profile_memory_revoke")
	memoryCopy := url.Values{"screen": {devicesScreen}, "action": {profileMemoryReceiveOn}, "target": {nb.ID}, "area": {"project-sema"}}
	if w := call(http.MethodGet, "/ui?screen="+url.QueryEscape(devicesScreen), nil); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), "Принимать копию памяти кода") || !strings.Contains(w.Body.String(), profileMemoryReceiveOn) {
		t.Fatalf("веб-экран не показал разрешение на приём, HTTP %d", w.Code)
	}
	call(http.MethodPost, "/do", memoryCopy)
	copyScopes, err := a.ProfileMemoryReceiveScopes(ctx, nb.ID)
	check(err)
	if len(copyScopes) != 0 {
		t.Fatal("приём разрешён без подтверждения")
	}
	memoryCopy.Set("confirm_copy", "true")
	if w := call(http.MethodPost, "/do", memoryCopy); w.Code != http.StatusOK {
		t.Fatalf("выдача приёма, HTTP %d: %.300s", w.Code, w.Body.String())
	}
	copyScopes, err = a.ProfileMemoryReceiveScopes(ctx, nb.ID)
	check(err)
	if len(copyScopes) != 1 || copyScopes["project-sema"].Revision == "" {
		t.Fatal("разрешение на приём не выдано")
	}
	// The saved grant remains revocable while exchange is paused.
	a.Enabled = func() bool { return false }
	page("space_profile_revoke")
	fields.Set("action", "space_profile_revoke")
	if w := call(http.MethodPost, "/do", fields); w.Code != http.StatusOK {
		t.Fatalf("веб-запрос не отозвал право, HTTP %d", w.Code)
	}
	a.Enabled = func() bool { return true }
	if a.ProfileAllowed(nb.ID) {
		t.Fatal("право восстановилось после включения обмена")
	}
	check(server.eng.AllowProfile(nb.ID, true))
	scopes, err = a.GrantedProfileCodeMemory(ctx, nb.ID)
	check(err)
	if len(scopes) != 0 {
		t.Fatalf("просмотр восстановился после новой выдачи профиля: %v", scopes)
	}
}

func TestSpaceProfileStateKeepsSelectionOffline(t *testing.T) {
	s, st := testServer(t)
	st.SetSourceDesk(true)
	read := func() *spaceExchange {
		t.Helper()
		doc, err := s.buildScreenForPhone(spaceProfileState, "", "", 0, false, false, deskLayout)
		if err != nil || doc.SpaceExchange == nil {
			t.Fatalf("экран состояния: %v", err)
		}
		return doc.SpaceExchange
	}
	if current := read(); current.ProfileStatus != "На этом Mac" || current.ProfileSelected {
		t.Fatalf("состояние нового профиля: %+v", current)
	}
	if err := st.SetSetting("profile.backend_peer", "de742c14-947c-4c24-b7b7-80e4223aa48b"); err != nil {
		t.Fatal(err)
	}
	if current := read(); current.ProfileStatus != "Нет связи · на этом Mac" || !current.ProfileSelected || current.ProfilePeer != "" {
		t.Fatalf("состояние при потере связи: %+v", current)
	}
	req := actionRequest{Action: "space_profile_select", Screen: spaceProfileScreen,
		owner: true, desk: true, ctx: context.Background()}
	if _, err := s.agentsActions(req); err == nil {
		t.Fatal("переключили профиль без подтверждения")
	}
	req.Params = map[string]string{"confirmed": "true"}
	if _, err := s.agentsActions(req); err != nil {
		t.Fatal(err)
	}
	if current := read(); current.ProfileStatus != "На этом Mac" || current.ProfileSelected {
		t.Fatalf("состояние после возврата: %+v", current)
	}
}
