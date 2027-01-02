package engine

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestResetSpacePermissions(t *testing.T) {
	e, s := newTestEngine(t, "", nil)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Mac", "PC"} {
		check(s.SaveAgent(&store.Agent{Name: name, Role: RoleResident, Can: []string{CanMemory, "обмен"}, Allowed: []string{CanMemory, "обмен"}, Cert: "test", Fingerprint: name}))
	}
	check(s.SaveAgent(&store.Agent{Name: "gate", Role: RoleGateway, Can: []string{CanGateway}, Allowed: []string{CanGateway}}))
	check(s.AddInvite("code", "other", RoleResident, time.Now().Add(time.Hour)))
	check(s.AddInvite("gateway", "gate", RoleGateway, time.Now().Add(time.Hour)))
	check(s.SaveSetting(FederationEnabled, "true"))
	check(s.SaveSetting(DevelopmentEnabled, "true"))
	check(s.AddDevelopmentRule(store.DevelopmentRule{Agent: "Mac", Client: "Codex", Path: "/example", Peer: "PC", Fingerprint: "Mac", Process: true}))
	m, err := s.MemoryConsumer(store.ConsumerMCP, "Codex", "/example")
	check(err)
	chat, err := s.MemoryConsumer(store.ConsumerChat, "Сёма", "")
	check(err)
	for _, c := range []*store.MemoryConsumer{m, chat} {
		check(s.SetConsumerAreas(c.ID, []string{"test"}))
	}
	check(e.saveLease(modelLease{Mode: "grant", Peer: "PC", Keys: true}))
	if !e.DevelopmentOn() || !e.FederationOn() || !e.AgentAllowed("Mac", CanMemory) {
		t.Fatal("не выданы тестовые права")
	}
	check(e.ResetSpacePermissions())
	check(e.ResetSpacePermissions())
	for _, name := range []string{"Mac", "PC"} {
		a, ok := s.Agent(name)
		if !ok || len(a.Allowed) > 0 || a.Cert != "test" || a.State != store.AgentOK || len(a.Can) != 2 {
			t.Fatal("повреждено подключение", name)
		}
	}
	if !e.AgentAllowed("gate", CanGateway) || e.FederationOn() || e.DevelopmentOn() {
		t.Fatal("настройки после отзыва")
	}
	if _, ok := s.UseInvite("code"); ok {
		t.Fatal("приглашение действует")
	}
	if _, ok := s.UseInvite("gateway"); !ok {
		t.Fatal("затронут шлюз")
	}
	if rules, err := s.DevelopmentRules(); err != nil || len(rules) > 0 {
		t.Fatal("правила разработки остались", err)
	}
	m, err = s.MemoryConsumerByID(m.ID)
	check(err)
	chat, err = s.MemoryConsumerByID(chat.ID)
	check(err)
	if len(m.Areas) != 0 || len(chat.Areas) != 1 {
		t.Fatal("области не изолированы")
	}
	if l := e.lease(); l.Mode != "local" || l.Keys || l.Peer != "" {
		t.Fatal("сохранилась аренда")
	}
	if data, err := s.LoadModelControl(); err != nil || len(data) > 0 {
		t.Fatal("права моделей сохранились в базе")
	}
}
