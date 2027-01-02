package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
)

func TestProfileMenuOpensEveryPublishedScreen(t *testing.T) {
	desk, local := testServer(t)
	host, _ := testServer(t)
	local.SetSourceDesk(true)
	const token = "remote-profile-menu-test-desk-token"
	t.Setenv(auth.DeskTokenEnv, token)
	_, err := auth.TakeDeskToken()
	profileCheck(t, err)
	t.Cleanup(func() { _, _ = auth.TakeDeskToken() })
	_ = host.Handler()
	handler := desk.Handler()
	desktopID, hostID := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))

	open := func(peer, screen string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/ui?screen="+url.QueryEscape(screen), nil)
		r.Host = "localhost"
		r.RemoteAddr = "127.0.0.1:1250"
		r.Header.Set("X-Sema-Layout", "desk")
		r.Header.Set(profilePeerHeader, peer)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	document := func(peer, screen string) Document {
		t.Helper()
		w := open(peer, screen)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s in %s: %d %s", screen, peer, w.Code, w.Body.String())
		}
		var doc Document
		profileCheck(t, json.Unmarshal(w.Body.Bytes(), &doc))
		return doc
	}
	unavailable := []string{"scripts", "modules", "health", "vault"}
	localDoc := document("local", "chats")
	localRoots := make(map[string]bool)
	for _, item := range localDoc.Screens {
		localRoots[item.ID] = true
	}
	for _, screen := range unavailable {
		if !localRoots[screen] {
			t.Errorf("local profile lost %s", screen)
		}
	}

	profileCheck(t, desk.eng.SelectProfile(t.Context(), hostID.ID))
	devices := document(hostID.ID, folderMemoryCopyScreen)
	foundCopies := false
	for _, block := range devices.Components {
		foundCopies = foundCopies || block.Title == "Копии памяти папок"
	}
	if !foundCopies {
		t.Fatal("local owner lost the folder copy controls while using a remote profile")
	}
	serverDoc := &Document{modelControlLive: true}
	profileCheck(t, host.buildAgents(serverDoc, folderMemoryCopyScreen, "", 0))
	if serverDoc.Heading != devices.Heading || len(serverDoc.Components) == 0 {
		t.Fatal("server owner lost the folder copy screen")
	}
	if err := host.buildAgents(&Document{guest: true}, folderMemoryCopyScreen, "", 0); err == nil {
		t.Fatal("guest could open folder memory controls")
	}
	for _, action := range []string{folderMemorySendOn, folderMemorySendOff, folderMemoryReceiveOn, folderMemoryReceiveOff} {
		req := actionRequest{Screen: folderMemoryCopyScreen, Action: action}
		if !profileLocalActionRequest(req) || profileDataActionRequest(req) || profileRemoteUI(folderMemoryCopyScreen) || profileLocalUI(devicesScreen) {
			t.Fatalf("folder copy controls must apply only to the owner's local profile: %s", action)
		}
	}
	seen := make(map[string]bool)
	for _, start := range []string{"chats", "settings"} {
		doc := document(hostID.ID, start)
		roots := make(map[string]bool)
		for _, item := range doc.Screens {
			roots[item.ID] = true
		}
		for _, required := range []string{"ask", "notifications", "inbox", "calendar", "files", wikiScreen, "tasks", "settings"} {
			if !roots[required] {
				t.Errorf("%s menu lost available root %s", start, required)
			}
		}
		for _, denied := range unavailable {
			if roots[denied] {
				t.Errorf("%s menu advertises forbidden root %s", start, denied)
			}
		}
		var visit func([]Screen)
		visit = func(items []Screen) {
			for _, item := range items {
				if !seen[item.ID] {
					seen[item.ID] = true
					document(hostID.ID, item.ID)
				}
				if item.Add != nil && item.Add.Action == "$goto" && !seen[item.Add.Target] {
					seen[item.Add.Target] = true
					document(hostID.ID, item.Add.Target)
				}
				visit(item.Children)
			}
		}
		visit(doc.Screens)
	}
	for _, screen := range unavailable {
		w := open(hostID.ID, screen)
		if w.Code != http.StatusForbidden {
			t.Errorf("remote policy for %s changed: HTTP %d", screen, w.Code)
		}
	}
}

func TestProfileMenuFiltersChildrenAndActions(t *testing.T) {
	screens := []Screen{
		{ID: "module:external", Children: []Screen{{ID: "files"}, {ID: "modules"}}},
		{ID: "ask", Add: &Action{Action: "new_chat"}, Children: []Screen{
			{ID: "chat:1"}, {ID: "chat:2", Add: &Action{Action: "$goto", Target: "health"}},
		}},
		{ID: "settings", Add: &Action{Action: "install_module"}},
	}
	got := profileMenu(screens)
	if len(got) != 3 || got[0].ID != "files" || got[1].ID != "ask" || got[2].ID != "settings" {
		t.Fatalf("unexpected menu: %+v", got)
	}
	if len(got[1].Children) != 2 || got[1].Children[1].Add != nil ||
		got[1].Add == nil || got[1].Add.Action != "new_chat" || got[2].Add != nil {
		t.Fatalf("unexpected menu actions: %+v", got)
	}
	if len(screens[0].Children) != 2 || screens[1].Children[1].Add == nil {
		t.Fatal("filter modified shared source menu")
	}
}
