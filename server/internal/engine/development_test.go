package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDevelopmentDelivery(t *testing.T) {
	e, st := newTestEngine(t, "модель", &fakeProvider{answer: "ok"})
	a := &store.Agent{Name: "agent", State: store.AgentOK, Fingerprint: "ab", Can: []string{CanMemory}, Allowed: []string{CanMemory}}
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	v := developmentEvent{Event: strings.Repeat("12", 16), Peer: strings.Repeat("ab", 32), Path: "/work", Client: "Codex", Stage: "process", Expires: time.Now().Unix() + 3600, Text: "единая запись"}
	call := func(want bool) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(v)
		out, err := e.handleAgentAsk(context.Background(), a.Name, "память.development.v1", raw)
		if (err == nil) != want {
			t.Fatalf("%s: want success %t, got %v", v.Stage, want, err)
		}
		if err != nil {
			return nil
		}
		return out.(map[string]any)
	}
	call(false)
	rule := DevelopmentRule{Agent: a.Name, Fingerprint: a.Fingerprint, Client: v.Client, Path: v.Path, Peer: v.Peer, Process: true, Export: true}
	var old string
	save := func() {
		if old != "" {
			if err := st.DeleteDevelopmentRule(old); err != nil {
				t.Fatal(err)
			}
		}
		old = rule.ID()
		if err := st.AddDevelopmentRule(rule); err != nil {
			t.Fatal(err)
		}
	}
	save()
	call(false)
	origin := e.ExternalOrigin(v.Client, v.Path)
	if err := st.SetConsumerAreas(origin.Consumer.ID, []string{"код"}); err != nil {
		t.Fatal(err)
	}
	area, ok := st.MemoryArea("код")
	if !ok {
		t.Fatal("нет области")
	}
	area.Outbound = true
	if err := st.SaveMemoryArea(area); err != nil {
		t.Fatal(err)
	}
	call(false)
	if err := st.SaveSetting(DevelopmentEnabled, "true"); err != nil {
		t.Fatal(err)
	}
	v.Stage = "check-process"
	call(true)
	if st.OpenMemorySession(origin.Consumer.ID) != nil {
		t.Fatal("проверка создала сессию")
	}
	v.Stage = "process"
	for range 2 {
		if call(true)["result"] != v.Text {
			t.Fatal("нет результата")
		}
	}
	v.Text += "!"
	call(false)
	v.Text = "единая запись"
	if s := st.OpenMemorySession(origin.Consumer.ID); s == nil || s.Summary != v.Text {
		t.Fatalf("повтор %#v", s)
	}
	area.Outbound = false
	if err := st.SaveMemoryArea(area); err != nil {
		t.Fatal(err)
	}
	if call(true)["result"] != nil {
		t.Fatal("закрытая область")
	}
	v.Stage = "result"
	v.Event = strings.Repeat("34", 16)
	call(false)
	rule.Import = true
	save()
	for range 2 {
		if call(true)["result"] != nil {
			t.Fatal("цикл импорта")
		}
	}
	if s := st.OpenMemorySession(origin.Consumer.ID); strings.Count(s.Summary, v.Text) != 2 {
		t.Fatal(s.Summary)
	}
	v.Path = "/other"
	call(false)
	v.Path = "/work"
	v.Expires = 1
	call(false)
	v.Expires = time.Now().Unix() + 60
	v.Stage = "check-result"
	rule.Import = false
	save()
	call(false)
}
