package api

import (
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDevelopmentRuleActions(t *testing.T) {
	s, st := testServer(t)
	a := &store.Agent{Name: "machine", State: store.AgentOK, Fingerprint: "ab", Can: []string{engine.CanMemory}, Allowed: []string{engine.CanMemory}}
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	req := actionRequest{Action: "add_development_rule", Params: map[string]string{
		"agent": "machine", "client": "Codex", "path": "/project", "peer": strings.Repeat("12", 32), "process": "true", "import": "true",
	}}
	if _, err := s.execute(req); err == nil {
		t.Fatal("нет областей")
	}
	id := s.eng.ExternalOrigin("Codex", "/project").Consumer.ID
	if err := st.SetConsumerAreas(id, []string{"код"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.execute(req); err != nil {
		t.Fatal(err)
	}
	if _, err := s.execute(req); err == nil {
		t.Fatal("повтор")
	}
	list, err := s.eng.DevelopmentRules()
	if err != nil || len(list) != 1 || list[0].Export || !list[0].Import {
		t.Fatalf("%+v %v", list, err)
	}
	section, err := s.developmentSection()
	if err != nil || len(section.Children) != 2 {
		t.Fatal("нет строки правила", err)
	}
	action := section.Children[0].Actions[0]
	if _, err := s.execute(actionRequest{Action: action.Action, Target: action.Target}); err != nil {
		t.Fatal(err)
	}
	if list, err = s.eng.DevelopmentRules(); err != nil || len(list) != 0 {
		t.Fatal("правило осталось", err)
	}
}
