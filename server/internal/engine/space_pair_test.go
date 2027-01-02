package engine

import (
	"context"
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
	"time"
)

func TestSpaceInviteRequiresSeparateConfirmation(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nodes := map[string]*store.Federation{}
	setup := func() (*Engine, store.FedNode) {
		e, s := newTestEngine(t, "", nil)
		_, err := e.EnsureRoot()
		check(err)
		check(s.SaveSetting(FederationEnabled, "true"))
		check(s.SaveAgent(&store.Agent{Name: "Mac", Role: RoleResident, Can: []string{"обмен"}, Allowed: []string{"обмен"}, Fingerprint: "test"}))
		f := e.Federation()
		f.Online = func(string) bool { return true }
		me, err := f.Identity()
		check(err)
		nodes[me.Address] = f
		f.Relay = func(ctx context.Context, _ string, p store.Packet) (store.Packet, error) {
			return nodes[p.To].Receive(ctx, "Mac", p)
		}
		return e, me
	}
	a, na := setup()
	b, nb := setup()
	g, err := a.Federation().NewGroup("Личное")
	check(err)
	code, err := a.Federation().Invite("Mac", g, time.Minute)
	check(err)
	ask := func(addr string) error {
		raw, _ := json.Marshal(map[string]string{"code": code, "from": addr})
		_, err := b.handleAgentAsk(context.Background(), "Mac", "обмен.приглашение", raw)
		return err
	}
	if ask(nb.Address) == nil {
		t.Fatal("неверный отправитель")
	}
	check(ask(na.Address))
	if ask(na.Address) == nil {
		t.Fatal("повторное приглашение")
	}
	for _, e := range []*Engine{a, b} {
		peers, err := e.Federation().Peers()
		check(err)
		if len(peers) != 1 || peers[0].Active() || peers[0].Local {
			t.Fatal("связь без сверки")
		}
	}
}
