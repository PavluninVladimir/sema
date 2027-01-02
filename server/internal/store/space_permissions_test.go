package store

import (
	"testing"
	"time"
)

func TestResetSpacePermissionsFederation(t *testing.T) {
	a, b, g := linked(t)
	peer := node(t, b).ID
	fedCheck(t, a.SetPersonalChannel(peer, true))
	_, err := a.Invite("relay", g, time.Hour)
	fedCheck(t, err)
	a.personal.incoming = map[string]*personalPart{peer: {digest: "partial"}}
	_, err = a.s.db.Exec("INSERT INTO work_grants(id,peer) VALUES ('g',?)", peer)
	fedCheck(t, err)
	_, err = a.s.db.Exec("INSERT INTO federation_grants(id,peer) VALUES ('g',?)", peer)
	fedCheck(t, err)
	fedCheck(t, a.ResetSpacePermissions())
	if len(a.personal.incoming) != 0 || len(a.PersonalChannels()) != 0 {
		t.Fatal("сохранился канал")
	}
	for _, q := range []string{"work_grants WHERE revoked=0", "federation_grants", "federation_invitations WHERE revoked=0", "federation_memberships WHERE role<>'paused'"} {
		var n int
		fedCheck(t, a.s.db.QueryRow("SELECT count(*) FROM "+q).Scan(&n))
		if n != 0 {
			t.Fatal(q)
		}
	}
	p, err := a.peer(peer)
	fedCheck(t, err)
	if p.Local || p.Agent != "relay" || !p.Remote {
		t.Fatal("сброшена неверная сторона")
	}
	if agent, ok := b.s.Agent("relay"); !ok || len(agent.Allowed) != 1 {
		t.Fatal("затронуто другое пространство")
	}
}

func TestResetSpacePermissionsRollback(t *testing.T) {
	f := testFed(t)
	_, err := f.s.db.Exec("CREATE TRIGGER fail_reset BEFORE DELETE ON model_control BEGIN SELECT RAISE(ABORT,'test'); END")
	fedCheck(t, err)
	fedCheck(t, f.s.SaveModelControl([]byte("test")))
	if err = f.ResetSpacePermissions(); err == nil {
		t.Fatal("нет ошибки")
	}
	if agent, ok := f.s.Agent("relay"); !ok || len(agent.Allowed) != 1 {
		t.Fatal("частичный отзыв")
	}
}

func TestResetSpacePermissionsJournalsSettings(t *testing.T) {
	f := testFed(t)
	const key = "profile.backend_peer"
	const peer = "old-profile"
	fedCheck(t, f.s.SetSetting(key, peer))
	_, err := f.s.db.Exec(`CREATE TRIGGER broken_reset_log BEFORE INSERT ON settings_log
 WHEN NEW.key='profile.backend_peer' AND NEW.removed=1
 BEGIN SELECT RAISE(ABORT,'test'); END`)
	fedCheck(t, err)
	if err := f.ResetSpacePermissions(); err == nil {
		t.Fatal("reset succeeded without the journal entry")
	}
	if f.s.Setting(key, "") != peer {
		t.Fatal("reset partially committed before the journal entry")
	}

	_, err = f.s.db.Exec("DROP TRIGGER broken_reset_log")
	fedCheck(t, err)
	fedCheck(t, f.ResetSpacePermissions())
	log, err := f.s.SettingsLog("", 10)
	fedCheck(t, err)
	for _, change := range log {
		if change.Key == key && change.Removed && change.Before == peer {
			return
		}
	}
	t.Fatal("profile removal missing from the journal")
}
