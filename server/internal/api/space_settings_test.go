package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestSpaceGuidedExchangePreview(t *testing.T) {
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	nodes := map[string]*store.Federation{}
	setup := func() (*Server, *store.Federation, store.FedNode) {
		s, st := testServer(t)
		_, rootErr := s.eng.EnsureRoot()
		check(rootErr)
		check(st.SaveAgent(&store.Agent{Name: "relay", State: store.AgentOK, Fingerprint: "local", Can: []string{"обмен"}, Allowed: []string{"обмен"}}))
		s.linksVia = func() []string { return []string{"relay · на связи 1m"} }
		f := s.eng.Federation()
		f.Enabled = func() bool { return true }
		f.Online = func(string) bool { return true }
		n, e := f.Identity()
		check(e)
		nodes[n.Address] = f
		f.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
			return nodes[p.To].Receive(c, "relay", p)
		}
		return s, f, n
	}
	s, a, na := setup()
	_, b, nb := setup()
	g, e := a.NewGroup("test")
	check(e)
	code, e := a.Invite("relay", g, time.Minute)
	check(e)
	ctx := context.Background()
	_, e = b.Join(ctx, "relay", code)
	check(e)
	check(a.Confirm(ctx, nb.ID, nb.Fingerprint()))
	check(b.Confirm(ctx, na.ID, na.Fingerprint()))
	page := func(tab string) *Document {
		d, err := s.buildScreenForPhone(spaceSettingsPrefix+tab, "", "", 0, false, false, deskLayout)
		check(err)
		return d
	}
	if d := page("choose"); len(d.Components) != 1 || d.Components[0].Actions[0].Target != spaceSettingsPrefix+"review-"+nb.ID {
		t.Fatal("нет выбора получателя")
	}
	preview := func() bool {
		d := page("review-" + nb.ID)
		for _, c := range d.Components {
			for _, act := range c.Actions {
				if act.Action == "personal_sync_on" && act.Target == nb.ID && act.Confirm != "" {
					return true
				}
			}
		}
		return false
	}
	if !preview() {
		t.Fatal("нет подтверждения")
	}
	if _, on := a.PersonalChannel(nb.ID); on {
		t.Fatal("просмотр включил обмен")
	}
	s.linksVia = func() []string { return nil }
	if preview() {
		t.Fatal("нет связи")
	}
	if _, err := s.agentsActions(actionRequest{Action: "personal_sync_on", Target: nb.ID}); err == nil {
		t.Fatal("пропавшая связь")
	}
}

func TestSpaceConnectionsLeadDirectlyToSync(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveAgent(&store.Agent{Name: localSpaceAgent, State: store.AgentOK, Can: []string{"обмен"}, Allowed: []string{"обмен"}}); err != nil {
		t.Fatal(err)
	}
	s.eng.Federation().Enabled = func() bool { return true }
	s.linksVia = func() []string { return []string{localSpaceAgent + " · на связи 1m"} }
	for _, screen := range []string{exchangeScreen, spaceSettingsPrefix + "modes"} {
		doc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		controls := deskControls(t, screen, doc)
		for _, path := range []string{spaceSettingsPrefix + "devices", spaceSettingsPrefix + "choose"} {
			if !controls["$goto → "+path] {
				t.Errorf("%s: нет перехода к %s", screen, path)
			}
		}
		for _, path := range []string{spaceMail, modelControlScreen, spaceSettingsPrefix + "modes", spaceSettingsPrefix + "calendar", spaceSettingsPrefix + "code"} {
			if controls["$goto → "+path] {
				t.Errorf("%s: лишний переход к %s", screen, path)
			}
		}
	}
}

func TestSpaceResetRequiresConfirmation(t *testing.T) {
	s, st := testServer(t)
	a := &store.Agent{Name: "machine", State: store.AgentOK, Can: []string{"обмен"}, Allowed: []string{"обмен"}}
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	d, err := s.buildScreenForPhone(spaceSettingsPrefix+"reset", "", "", 0, false, false, deskLayout)
	if err != nil || len(d.Components) != 2 {
		t.Fatal(err)
	}
	action := d.Components[1].Actions[0]
	if action.Action != "space_reset_permissions" || action.Confirm == "" {
		t.Fatal(action)
	}
	req := actionRequest{desk: true, owner: true, ctx: context.Background(), Action: action.Action, Screen: d.Screen, Target: action.Target}
	for i := 0; i < 4; i++ {
		bad := req
		if i > 0 {
			bad.Params = map[string]string{"confirmed": "true"}
		}
		switch i {
		case 1:
			bad.desk = false
		case 2:
			bad.owner = false
		case 3:
			bad.Screen = agentsScreen
		}
		if _, err := s.execute(bad); err == nil || !s.eng.AgentAllowed("machine", "обмен") {
			t.Fatal("unconfirmed", i)
		}
	}
	req.Params = map[string]string{"confirmed": "true"}
	if next, err := s.execute(req); err != nil || next != spaceSettingsPrefix+"reset-done" || s.eng.AgentAllowed("machine", "обмен") {
		t.Fatal(err, next)
	}
	if _, ok := st.Agent("machine"); !ok {
		t.Fatal("lost agent")
	}
}

func TestSpaceInviteFailure(t *testing.T) {
	for reason, want := range map[string]string{"space_pair_unsupported": "старая версия", "space_pair_timeout": "истекло", "агент не получил подтверждение подключения": "у часов", "вторая Сёма не приняла приглашение. Проверьте версию и разрешение обмена": "На Mac запрос подтверждён", "secret": "ответ от агента"} {
		if got := spaceInviteFailure(errors.New(reason)).Error(); !strings.Contains(got, want) || strings.Contains(got, "secret") {
			t.Fatal(got)
		}
	}
}
