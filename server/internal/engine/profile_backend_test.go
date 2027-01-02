package engine

import (
	"context"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProfileSelectionFallbackAndRevocation(t *testing.T) {
	desk, host, desktop, server := pairedControlEngines(t)
	desk.store.SetSourceDesk(true)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if desk.SelectProfile(ctx, server.ID) == nil || host.ProfileAccessAllowed(desktop.ID) {
		t.Fatal("pairing alone granted profile access")
	}
	check(host.AllowProfile(desktop.ID, true))
	check(desk.SelectProfile(ctx, server.ID))
	if desk.SelectedProfilePeer() != server.ID || desk.RemoteProfilePeer() != server.ID || !desk.profileWorkersPaused() {
		t.Fatal("selection did not activate server profile")
	}
	desk.ProfileConnectionFailed(server.ID)
	if desk.SelectedProfilePeer() != server.ID || desk.RemoteProfilePeer() != "" || desk.profileWorkersPaused() {
		t.Fatal("fallback did not keep selection")
	}
	desk.checkSelectedProfile(ctx)
	if desk.RemoteProfilePeer() != server.ID {
		t.Fatal("profile did not reconnect")
	}
	desk.Federation().Online = func(string) bool { return false }
	if desk.RemoteProfilePeer() != "" || desk.SelectedProfilePeer() != server.ID {
		t.Fatal("offline agent did not trigger fallback")
	}
	desk.Federation().Online = func(string) bool { return true }
	desk.checkSelectedProfile(ctx)
	check(host.AllowProfile(desktop.ID, false))
	desk.checkSelectedProfile(ctx)
	if desk.RemoteProfilePeer() != "" {
		t.Fatal("revoked grant still lets desktop use the host")
	}
	check(host.AllowProfile(desktop.ID, true))
	desk.checkSelectedProfile(ctx)
	check(desk.ResetSpacePermissions())
	if desk.SelectedProfilePeer() != "" || desk.RemoteProfilePeer() != "" {
		t.Fatal("reset kept the selected profile")
	}
	check(host.ResetSpacePermissions())
	if host.ProfileAccessAllowed(desktop.ID) {
		t.Fatal("reset kept the server grant")
	}
}

func TestProfileSettingsForTransferredGmail(t *testing.T) {
	desk, host, desktop, server := pairedControlEngines(t)
	desk.store.SetSourceDesk(true)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	desk.conf.Mail = config.Mail{Name: "desk", Username: "owner@example.test", Auth: "gmail"}
	host.conf.Mail = config.Mail{Name: "host", Username: "owner@example.test", Auth: "gmail"}
	check(host.AllowProfile(desktop.ID, true))
	if desk.SelectProfile(ctx, server.ID) == nil {
		t.Fatal("both devices could load the same Gmail")
	}
	check(host.store.SaveMailConf("host", &store.MailConf{Connected: "2026-01-02T03:04:05Z", Mode: store.ModeReadOnly, SyncMode: "timer", SyncMinutes: 15}))
	check(desk.store.SaveMailConf("desk", &store.MailConf{SMTPSecret: "desk-smtp", Password: "sample-desktop-password"}))
	check(host.store.SaveSetting(agentOffNotifyDef, "300"))
	fields := []string{"headers"}
	check(host.ChangeMailControl(ctx, "grant", desktop.ID, "host", fields))
	check(desk.TransferReviewedMail(ctx, server.ID, "", fields, map[string]string{"desk": "owner@example.test"}))
	check(desk.SelectProfile(ctx, server.ID))
	desk.ProfileConnectionFailed(server.ID)
	c := desk.store.MailConf("desk")
	if c.Mode != store.ModeReadOnly || c.SyncMode != "timer" || c.SyncMinutes != 15 || c.SMTPSecret != "desk-smtp" || c.Password != "sample-desktop-password" {
		t.Fatalf("unexpected offline mailbox settings %+v", c)
	}
	if desk.store.SettingInt(agentOffNotifyDef) != 300 || desk.RequireMailSource("desk") == nil {
		t.Fatal("agent preferences or Gmail route did not survive fallback")
	}
}
