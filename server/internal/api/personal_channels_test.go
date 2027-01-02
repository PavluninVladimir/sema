package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPersonalChannelScreen(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen("settings:agents~sync", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	if doc.Heading != "Синхронизация пространства" || !strings.Contains(string(b), "Личные задачи") || !strings.Contains(string(b), "Обмен выключен") {
		t.Fatalf("нет состава личного пространства: %s", b)
	}
	if _, err = s.execute(actionRequest{Action: "personal_sync_on", Target: "unknown"}); err == nil {
		t.Fatal("неизвестное устройство принято")
	}
}

func TestSpaceExchangeSummary(t *testing.T) {
	s, _ := testServer(t)
	doc := &Document{deskLive: true}
	if err := s.buildPersonalChannels(doc); err != nil {
		t.Fatal(err)
	}
	if x := doc.SpaceExchange; x == nil || x.Connected || x.Enabled || len(x.Destinations) != 0 {
		t.Fatal(x)
	}
	links := map[string]string{"Mac": "1 мин"}
	if availableForExchange(links, "Mac", false) || availableForExchange(links, "Other", true) || !availableForExchange(links, "Mac", true) {
		t.Fatal("wrong agent or missing permission")
	}
}

func TestDesktopAgentInSpaceOnly(t *testing.T) {
	for _, addr := range []string{agentsScreen, syncScreen, agentCAScreen} {
		if !hiddenDeskSetting(addr) {
			t.Fatal(addr)
		}
		doc := &Document{PanelTitle: "Настройки", Components: []Component{{Type: "crumb", Actions: []Action{{Action: "$goto", Target: settingsSystem}}}, {Type: "row", Actions: []Action{{Action: "$goto", Target: addr}}}}}
		spaceAgentNavigation(doc, agentsScreen)
		if doc.PanelTitle != "" || len(doc.Components) != 1 {
			t.Fatal(addr)
		}
		spaceAgentNavigation(doc, settingsSystem)
		if len(doc.Components) != 0 {
			t.Fatal(addr)
		}
	}
}

func TestActualAgentInSpace(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreenForPhone(agentsScreen, "", "", 0, false, false, deskLayout)
	if err != nil || len(doc.Panel) != 0 {
		t.Fatal(err, doc.Screen, doc.PanelTitle, len(doc.Panel))
	}
	for _, addr := range []string{"settings", settingsSystem} {
		d, err := s.buildScreenForPhone(addr, "", "", 0, false, false, deskLayout)
		raw, _ := json.Marshal(d.Components)
		if err != nil || strings.Contains(string(raw), "settings:agents") {
			t.Fatal(err, addr)
		}
	}
}

func TestSpaceGuidedExchange(t *testing.T) {
	s, _ := testServer(t)
	for _, tab := range []string{exchangeScreen, spaceSettingsPrefix + "choose", spaceSettingsPrefix + "rights", spaceSettingsPrefix + "calendar", spaceSettingsPrefix + "code"} {
		d, err := s.buildScreenForPhone(tab, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(tab, err)
		}
		raw, _ := json.Marshal(d.Components)
		has := func(k string) bool { return strings.Contains(string(raw), k) }
		if len(d.Panel) > 0 || len(d.Components) == 0 || has("personal_sync_on") || s.eng.Federation().Enabled() {
			t.Fatal(tab, d.Heading)
		}
		if has("agenda-timing") != (tab == spaceSettingsPrefix+"calendar") {
			t.Fatal(tab)
		}
		if tab == exchangeScreen && (!has("Проверить права") || has("set_federation") || has("development-enabled")) {
			t.Fatal(string(raw))
		}
	}
}
