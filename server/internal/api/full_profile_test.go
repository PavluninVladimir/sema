package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/managedcode"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestFullProfileAcrossFederation(t *testing.T) {
	desk, local := testServer(t)
	host, remote := testServer(t)
	local.SetSourceDesk(true)
	remote.SetSourceDesk(false)
	profileCheck(t, local.SaveAccounts(nil))
	profileCheck(t, remote.SaveAccounts(nil))
	ctx, cancel := context.WithCancel(t.Context())
	desktopID, hostID := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, desk.eng.SelectProfile(ctx, hostID.ID))
	if err := desk.eng.EnableFullProfile(ctx, hostID.ID, nil); err == nil {
		t.Fatal("UI permission enabled the full profile")
	}

	const localKey, remoteKey = "notify.counter_all", "chats.nudge_max"
	profileCheck(t, local.SetSetting(localKey, "true"))
	profileCheck(t, remote.SetSetting(remoteKey, "8"))
	profileCheck(t, host.eng.AllowFullProfile(desktopID.ID, true))
	if enabled, _ := desk.eng.FullProfileStatus(); enabled {
		t.Fatal("server consent enabled the Desk without its owner")
	}
	if remote.Setting(localKey, "") != "" {
		t.Fatal("server received local data before explicit Desk consent")
	}

	source, err := filepath.EvalSymlinks(t.TempDir())
	profileCheck(t, err)
	profileCheck(t, exec.Command("git", "-C", source, "init", "-q").Run())
	const sourceName = "hello.go"
	const sourceText = "package example\nfunc Hello() string { return \"hello\" }\n"
	profileCheck(t, os.WriteFile(filepath.Join(source, sourceName), []byte(sourceText), 0600))
	const largeName = "README.md"
	largeText := strings.Repeat("Проверка передачи блоками после подтверждения.\n", 10_000)
	profileCheck(t, os.WriteFile(filepath.Join(source, largeName), []byte(largeText), 0600))
	const hiddenName = ".env"
	profileCheck(t, os.WriteFile(filepath.Join(source, hiddenName), []byte("NEVER_TRANSFERS=1"), 0600))
	bindings, err := json.Marshal(map[string][]string{"codeProjects": {source}})
	profileCheck(t, err)
	profileCheck(t, os.WriteFile(filepath.Join(desk.eng.DataDir(), "desk.json"), bindings, 0600))
	profileCheck(t, desk.eng.EnableFullProfile(ctx, hostID.ID, []string{source}))

	// Inject failures at the carrier boundary while keeping the real agent
	// underneath when SEMA_AGENT_TEST_BINARY is provided.
	f := desk.eng.Federation()
	relay := f.Relay
	var offline, dropReply atomic.Bool
	f.Relay = func(ctx context.Context, agent string, p store.Packet) (store.Packet, error) {
		if offline.Load() {
			return store.Packet{}, store.ErrFWait
		}
		packet, err := relay(ctx, agent, p)
		if dropReply.CompareAndSwap(true, false) {
			return store.Packet{}, errors.New("test reply lost")
		}
		return packet, err
	}
	done := make(chan struct{})
	go func() { defer close(done); desk.eng.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	wait := func(check func() bool) {
		t.Helper()
		timer := time.NewTimer(14 * time.Second)
		defer timer.Stop()
		for !check() {
			select {
			case <-timer.C:
				_, status := desk.eng.FullProfileStatus()
				t.Fatalf("profile did not converge: %s", status)
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	wait(func() bool {
		_, status := desk.eng.FullProfileStatus()
		return strings.Contains(status, "файлов кода: 2") &&
			local.Setting(remoteKey, "") == "8" && remote.Setting(localKey, "") == "true"
	})
	got, err := desk.eng.ReadFullProfileCode(source, sourceName)
	profileCheck(t, err)
	if string(got) != sourceText {
		t.Fatalf("wrong local code copy: %q", got)
	}
	got, err = desk.eng.ReadFullProfileCode(source, largeName)
	profileCheck(t, err)
	if string(got) != largeText {
		t.Fatalf("wrong size of streamed code file: %d", len(got))
	}
	if _, err := desk.eng.ReadFullProfileCode(source, hiddenName); err == nil {
		t.Fatal("excluded secret present in local code copy")
	}
	offline.Store(true)
	wait(func() bool { return desk.eng.RemoteProfilePeer() == "" })
	profileCheck(t, local.SetSetting(localKey, "false"))
	profileCheck(t, remote.SetSetting(remoteKey, "9"))
	if remote.Setting(localKey, "") != "true" || local.Setting(remoteKey, "") != "8" {
		t.Fatal("both sides should retain their last acknowledged state while offline")
	}
	dropReply.Store(true)
	offline.Store(false)
	wait(func() bool { return remote.Setting(localKey, "") == "false" && local.Setting(remoteKey, "") == "9" })

	offline.Store(true)
	profileCheck(t, local.SetSetting(remoteKey, "10"))
	profileCheck(t, remote.SetSetting(remoteKey, "11"))
	offline.Store(false)
	wait(func() bool {
		_, status := desk.eng.FullProfileStatus()
		return strings.Contains(status, "Конфликт синхронизации")
	})
	if local.Setting(remoteKey, "") != "10" || remote.Setting(remoteKey, "") != "11" {
		t.Fatal("concurrent edits were overwritten")
	}

	profileCheck(t, host.eng.AllowProfile(desktopID.ID, false))
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	if host.eng.Federation().FullProfileGrant(desktopID.ID) != "" {
		t.Fatal("restoring UI permission restored revoked full consent")
	}
	profileCheck(t, desk.eng.DisableFullProfile())
	if enabled, _ := desk.eng.FullProfileStatus(); enabled {
		t.Fatal("full profile opt-in survived explicit stop")
	}
}

func TestFullProfileReturnAcknowledgesExactCopyAndPreservesHostData(t *testing.T) {
	desk, local := testServer(t)
	host, remote := testServer(t)
	local.SetSourceDesk(true)
	remote.SetSourceDesk(false)
	desktopID, hostID := profilePair(t, desk, host)
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	profileCheck(t, desk.eng.SelectProfile(t.Context(), hostID.ID))
	origin, node, err := local.FullProfileOrigin()
	profileCheck(t, err)
	hostWorkspace, err := remote.FullProfileWorkspace()
	profileCheck(t, err)
	if origin == "" || node == "" || origin == hostWorkspace {
		t.Fatal("profile is missing a distinct immutable origin")
	}
	const localKey, remoteKey = "notify.counter_all", "chats.nudge_max"
	profileCheck(t, local.SetSetting(localKey, "true"))
	profileCheck(t, remote.SetSetting(remoteKey, "8"))
	profileCheck(t, host.eng.AllowFullProfile(desktopID.ID, true))
	source, err := filepath.EvalSymlinks(t.TempDir())
	profileCheck(t, err)
	profileCheck(t, exec.Command("git", "-C", source, "init", "-q").Run())
	const retained = "Исходник остаётся в пространстве\n"
	profileCheck(t, os.WriteFile(filepath.Join(source, "README.md"), []byte(retained), 0600))
	bindings, err := json.Marshal(map[string][]string{"codeProjects": {source}})
	profileCheck(t, err)
	profileCheck(t, os.WriteFile(filepath.Join(desk.eng.DataDir(), "desk.json"), bindings, 0600))
	profileCheck(t, desk.eng.EnableFullProfile(t.Context(), hostID.ID, []string{source}))
	f := desk.eng.Federation()
	relay := f.Relay
	var offline, lostFinal atomic.Bool
	offline.Store(true)
	f.Relay = func(ctx context.Context, agent string, p store.Packet) (store.Packet, error) {
		if offline.Load() {
			return store.Packet{}, store.ErrFWait
		}
		packet, err := relay(ctx, agent, p)
		if err == nil && host.eng.Federation().FullProfileGrant(desktopID.ID) == "" && lostFinal.CompareAndSwap(false, true) {
			return store.Packet{}, errors.New("test final receipt lost")
		}
		return packet, err
	}
	if err := desk.eng.SelectProfile(t.Context(), ""); err == nil || desk.eng.SelectedProfilePeer() != hostID.ID {
		t.Fatal("offline return switched to the local profile without a final check")
	}
	offline.Store(false)
	if err := desk.eng.SelectProfile(t.Context(), ""); err == nil || !lostFinal.Load() || desk.eng.SelectedProfilePeer() != hostID.ID {
		t.Fatalf("lost cleanup receipt must leave the return pending: %v", err)
	}
	if local.Setting(localKey, "") != "true" || local.Setting(remoteKey, "") != "8" ||
		remote.Setting(localKey, "") != "" || remote.Setting(remoteKey, "") != "8" {
		t.Fatal("cleanup failed to preserve the verified local copy and independently owned server data")
	}
	code, err := managedcode.OpenManaged(host.eng.DataDir(), desktopID.ID, host.eng.Federation().ProfileBinding(desktopID.ID))
	profileCheck(t, err)
	manifest, err := code.Manifest()
	profileCheck(t, err)
	if manifest.Revision != "" {
		t.Fatal("returned code snapshot is still present on the server")
	}
	cached, err := desk.eng.ReadFullProfileCode(source, "README.md")
	profileCheck(t, err)
	if string(cached) != retained {
		t.Fatal("returned code is missing from the Desk copy")
	}
	profileCheck(t, desk.eng.SelectProfile(t.Context(), ""))
	if desk.eng.SelectedProfilePeer() != "" || host.eng.Federation().FullProfileGrant(desktopID.ID) != "" {
		t.Fatal("receipt retry did not switch the executor and revoke the grant")
	}
	if host.eng.ProfileAccessAllowed(desktopID.ID) {
		t.Fatal("returned workspace still accepts old remote UI requests")
	}
	profileCheck(t, host.eng.AllowProfile(desktopID.ID, true))
	if !host.eng.ProfileAccessAllowed(desktopID.ID) || host.eng.Federation().FullProfileGrant(desktopID.ID) != "" {
		t.Fatal("explicitly reopening remote UI should leave full transfer disabled")
	}
	if final, finalNode, err := local.FullProfileOrigin(); err != nil || final != origin || finalNode != node {
		t.Fatal("return changed the profile origin")
	}
}
