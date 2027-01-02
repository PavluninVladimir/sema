package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProfileWikiCodeMemory(t *testing.T) {
	desk, local := testServer(t)
	host, remote := testServer(t)
	local.SetSourceDesk(true)
	remote.SetSourceDesk(false)
	profileCheck(t, local.SetSetting(auth.SettingLocalOpen, "false"))
	const token = "desktop-memory-test-token-with-sufficient-length"
	t.Setenv(auth.DeskTokenEnv, token)
	_, err := auth.TakeDeskToken()
	profileCheck(t, err)
	t.Cleanup(func() { _, _ = auth.TakeDeskToken() })
	_ = host.Handler()
	handler := desk.Handler()
	desktopID, hostID := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, desk.eng.SelectProfile(t.Context(), hostID.ID))

	read := func(screen, filter, tag, peer string) *httptest.ResponseRecorder {
		t.Helper()
		query := url.Values{"screen": {screen}, "filter": {filter}}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/ui?"+query.Encode(), nil)
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1250"
		r.Header.Set("X-Sema-Layout", "desk")
		r.Header.Set(profilePeerHeader, peer)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	expect := func(w *httptest.ResponseRecorder, status int, included string, excluded ...string) {
		t.Helper()
		if w.Code != status || !strings.Contains(w.Body.String(), included) {
			t.Fatalf("want HTTP %d with %q, got %d: %.1024s", status, included, w.Code, w.Body.String())
		}
		for _, bad := range excluded {
			if strings.Contains(w.Body.String(), bad) {
				t.Fatalf("unexpected %q in memory document", bad)
			}
		}
	}

	w := read(wikiScreen, "", "", hostID.ID)
	expect(w, 200, "Память")
	var wiki Document
	profileCheck(t, json.Unmarshal(w.Body.Bytes(), &wiki))
	var memory string
	for _, item := range wiki.Panel {
		if item.Title == "Память" {
			memory = item.ID
		}
	}
	if memory != "memory" {
		t.Fatalf("Wiki memory link = %q", memory)
	}

	expect(read(memory, "", "", hostID.ID), 200, "На сервере нет областей памяти кода",
		"Нет доступа к области", "локальная копия")
	expect(read(localCodeMemoryScreen, "", "", hostID.ID), 200, "На этом Mac нет областей памяти кода")

	const area = "код:sema"
	const other = "код:other"
	for _, name := range []string{area, other, "personal"} {
		profileCheck(t, remote.SaveMemoryArea(&store.MemoryArea{Name: name, Title: name, Outbound: name != area}))
	}
	profileCheck(t, remote.AddMemoryRule("mask", "profile-memory-secret=", "test"))
	profileCheck(t, local.SaveMemoryArea(&store.MemoryArea{Name: area, Title: area}))
	profileCheck(t, local.SaveMemoryArea(&store.MemoryArea{Name: "personal", Title: "Личная память"}))
	_, err = local.SaveMemory(&store.Memory{Area: "personal", Kind: store.MemFact, Text: "unrelated local memory", Confirmed: true})
	profileCheck(t, err)
	for _, record := range []*store.Memory{
		{Area: area, Kind: store.MemFact, Text: "authorized server memory", Confirmed: true},
		{Area: area, Kind: store.MemFact, Text: "unconfirmed memory"},
		{Area: area, Kind: store.MemFact, Text: "profile-memory-secret=classified", Confirmed: true},
		{Area: other, Kind: store.MemFact, Text: "ungranted code memory", Confirmed: true},
		{Area: "personal", Kind: store.MemFact, Text: "unrelated personal memory", Confirmed: true},
		{Area: area, Kind: store.MemFact, Text: "expired memory", Confirmed: true, Expires: "2020-01-01T00:00:00Z"},
	} {
		_, err := remote.SaveMemory(record)
		profileCheck(t, err)
	}
	_, err = local.SaveMemory(&store.Memory{Area: area, Kind: store.MemFact, Text: "local copy memory", Confirmed: true})
	profileCheck(t, err)
	w = read(memory, "", "", hostID.ID)
	expect(w, 200, "Нет доступа к области", "authorized server memory", "local copy memory")
	expect(w, 200, "Открыть память на этом Mac")
	w = read(localCodeMemoryScreen, "", "", hostID.ID)
	expect(w, 200, "local copy memory", "authorized server memory", "unrelated local memory", "Нет связи с сервером")
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("local memory must not be cached")
	}
	expect(read(localCodeMemoryScreen, "personal", "", hostID.ID), 200, "Нет доступных записей", "unrelated local memory")
	if desk.eng.RemoteProfilePeer() != hostID.ID {
		t.Fatal("opening local memory changed the active profile")
	}
	if profileAllowed(http.MethodGet, &url.URL{
		Path: "/api/ui", RawQuery: "screen=" + url.QueryEscape(localCodeMemoryScreen),
	}, nil) {
		t.Fatal("local memory screen is accessible through the remote profile protocol")
	}
	w = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/ui?screen="+localCodeMemoryScreen, nil)
	request.Host, request.RemoteAddr = "localhost", "127.0.0.1:1250"
	handler.ServeHTTP(w, request)
	if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
		t.Fatalf("local memory screen accepted a request without Desk credentials: %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "local copy memory") {
		t.Fatal("local memory was disclosed without Desk credentials")
	}
	f := host.eng.Federation()
	if err := f.SetProfileCodeMemory(desktopID.ID, "personal", true); err == nil {
		t.Fatal("accepted non-code area")
	}
	profileCheck(t, host.eng.SetProfileCodeMemory(desktopID.ID, area, true))
	w = read(memory, "", "", hostID.ID)
	expect(w, 200, "authorized server memory", "unconfirmed memory", "ungranted code memory",
		"unrelated personal memory", "expired memory", "local copy memory", "memory-graph", "toggle_memory", "profile-memory-secret")
	tag := w.Header().Get("ETag")
	if tag == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing memory cache policy")
	}
	expect(read(memory, area, tag, hostID.ID), 304, "")
	expect(read(memory, other, "", hostID.ID), 200, "Нет доступа к области", "ungranted code memory")
	profileCheck(t, host.eng.SetProfileCodeMemory(desktopID.ID, other, true))
	expect(read(memory, other, tag, hostID.ID), 200, "ungranted code memory", "authorized server memory")
	profileCheck(t, remote.DeleteMemoryArea(other))
	profileCheck(t, remote.SaveMemoryArea(&store.MemoryArea{Name: other, Title: other}))
	expect(read(memory, other, "", hostID.ID), 200, "Нет доступа к области", "ungranted code memory")
	expect(read("memory:graph", "", "", hostID.ID), 403, "")
	expect(read("memory~areas", "", "", hostID.ID), 403, "")
	expect(read("settings:memory~guardrails", "", "", hostID.ID), 403, "")

	profileCheck(t, host.eng.SetProfileCodeMemory(desktopID.ID, area, false))
	expect(read(memory, area, tag, hostID.ID), 200, "Нет доступа к области", "authorized server memory")
	profileCheck(t, host.eng.SetProfileCodeMemory(desktopID.ID, area, true))
	w = read(memory, area, tag, hostID.ID)
	expect(w, 200, "authorized server memory")

	profileCheck(t, host.eng.AllowProfile(desktopID.ID, false))
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	expect(read(memory, area, tag, hostID.ID), 200, "Нет доступа к области", "authorized server memory")
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, false))
	w = read(memory, "", tag, hostID.ID)
	expect(w, 200, "Нет доступа к профилю сервера", "local copy memory", "authorized server memory")
	if w.Header().Get(profileResetHeader) != "" || desk.eng.RemoteProfilePeer() != hostID.ID {
		t.Fatal("denial changed the active profile")
	}
	federation := desk.eng.Federation()
	relay := federation.Relay
	federation.Relay = func(context.Context, string, store.Packet) (store.Packet, error) {
		return store.Packet{}, errors.New("profile transport disconnected")
	}
	w = read(memory, "", tag, hostID.ID)
	expect(w, 503, "", "local copy memory", "authorized server memory")
	if w.Header().Get(profileResetHeader) != "1" || w.Header().Get(profilePeerHeader) != "local" {
		t.Fatal("transport failure did not direct Desk to restart the memory screen locally")
	}
	w = read(memory, "", "", "local")
	expect(w, 200, "local copy memory", "authorized server memory")
	expect(w, 200, "локальная копия на этом Mac")

	federation.Relay = relay
	expect(read(memory, "", "", "local"), 200, "Нет доступа к профилю сервера",
		"local copy memory", "authorized server memory", "Нет связи с сервером")
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, host.eng.SetProfileCodeMemory(desktopID.ID, area, true))
	profileCheck(t, desk.eng.SelectProfile(t.Context(), hostID.ID))
	expect(read(memory, "", "", hostID.ID), 200, "authorized server memory", "local copy memory")
}
