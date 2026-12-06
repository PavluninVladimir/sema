package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

// Раздел «Обновление» на «Обзоре» агента: одна заливка — «Обновить до …»,
// «Проверить сейчас» в «···», режим сегментами; без способа установки —
// плашка вместо кнопки; в списке агентов — капсула «есть 1.0.5».
func TestAgentUpdateSection(t *testing.T) {
	fx := secretsAgentsFix(t)
	s, st := fx.S, fx.St
	setInfo := func(name string, in engine.AgentUpdateInfo) {
		t.Helper()
		b, _ := json.Marshal(in)
		if err := st.SetAgentUpdateInfo(name, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetAgentVersion("мак", "1.0.3"); err != nil {
		t.Fatal(err)
	}
	setInfo("мак", engine.AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true, Via: "request",
		Page: "https://github.com/PavluninVladimir/sema-agent/releases/tag/1.0.5"})

	screen := entityAddr(agentsScreen, "мак", "")
	doc := serverDoc(t, s, screen)
	sec := docByID(doc, "agent-update")
	if sec == nil || sec.Title != "Обновление" {
		t.Fatalf("раздела «Обновление» нет: %+v", sec)
	}
	if last := doc.Components[len(doc.Components)-1]; last.ID != "agent-danger" {
		t.Fatalf("«Опасное» перестало быть последним: %q", last.ID)
	}
	primaries := 0
	for _, r := range sec.Children {
		for _, a := range r.Actions {
			if a.Style == "primary" {
				primaries++
			}
		}
	}
	if primaries != 1 {
		t.Fatalf("в разделе заливок %d, а нужна одна", primaries)
	}
	ver := docByID(doc, "agent-version")
	if len(ver.Actions) != 1 || ver.Actions[0].Action != "agent_update" || ver.Actions[0].Label != "Обновить до 1.0.5" {
		t.Fatalf("кнопка обновления: %+v", ver.Actions)
	}
	var menu []string
	for _, a := range ver.Menu {
		menu = append(menu, a.Action)
	}
	if !strings.Contains(strings.Join(menu, ","), "agent_update_check") || !strings.Contains(ver.Caption, "вышла 1.0.5") {
		t.Fatalf("«Проверить сейчас» не в «···» или нет «вышла»: %v · %q", menu, ver.Caption)
	}
	if f := docByID(doc, "agent-update-mode"); f == nil || f.Fields[0].Value != "по кнопке" || f.Submit.Action != "set_agent_update_mode" {
		t.Fatalf("режим обновления: %+v", f)
	}

	// список: капсула «есть 1.0.5» у «мака»
	list := serverDoc(t, s, agentsScreen)
	row := docByID(list, "agent-мак")
	found := false
	for _, b := range row.Badges {
		found = found || b.Text == "есть 1.0.5"
	}
	if !found || len(row.Badges) > 2 {
		t.Fatalf("капсулы строки: %+v", row.Badges)
	}

	// без способа установки — плашка и ни одной кнопки «Обновить»
	setInfo("мак", engine.AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true})
	doc = serverDoc(t, s, screen)
	if docByID(doc, "agent-update-noway") == nil {
		t.Fatal("без -update-via нет плашки")
	}
	for _, a := range docByID(doc, "agent-version").Actions {
		if a.Action == "agent_update" {
			t.Fatal("без способа установки кнопка «Обновить» осталась")
		}
	}

	// старый агент — своя плашка
	setInfo("мак", engine.AgentUpdateInfo{Unsupported: true})
	doc = serverDoc(t, s, screen)
	if docByID(doc, "agent-update-old") == nil {
		t.Fatal("старый агент не назван")
	}

	// режим сохраняется
	if _, err := s.execute(actionRequest{Action: "set_agent_update_mode", Target: "мак", Screen: screen,
		Params: map[string]string{"mode": "сам"}}); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.Agent("мак"); engine.AgentUpdateMode(a) != engine.AgentUpdateAuto {
		t.Fatalf("режим не сохранён: %q", a.UpdateMode)
	}
	if f := docByID(serverDoc(t, s, screen), "agent-update-mode"); f.Fields[0].Value != "сам" {
		t.Fatalf("после сохранения режим на экране %q", f.Fields[0].Value)
	}
	if _, err := s.execute(actionRequest{Action: "set_agent_update_mode", Target: "мак", Screen: screen,
		Params: map[string]string{"mode": "когда-нибудь"}}); err == nil {
		t.Fatal("непонятный режим принят")
	}

	// у отозванного агента раздела нет; приглашение предлагает режим
	if docByID(serverDoc(t, s, entityAddr(agentsScreen, "рабочая", "")), "agent-update") != nil {
		// у «рабочей» сменился отпечаток: обновлять того, кого не признаём, нельзя
		t.Fatal("агенту со сменившимся отпечатком предложено обновление")
	}
	inv := docByID(serverDoc(t, s, entityAddr(agentsScreen, agentsNew, "")), "agent-invite")
	has := false
	for _, f := range inv.Fields {
		has = has || (f.Name == "update" && f.Value == "по кнопке")
	}
	if !has {
		t.Fatal("в приглашении нет выбора «Обновлять»")
	}
}
