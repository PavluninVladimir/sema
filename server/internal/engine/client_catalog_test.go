package engine

import "testing"

func TestLegacyClientDefaultStaysUsableButOutOfNewCatalog(t *testing.T) {
	e, _ := newTestEngine(t, "тест", nil)
	if err := e.saveUserModels([]ModelConf{
		{Name: "Codex", Type: "cli", BaseURL: "codex", Model: "codex", ClientMissing: true},
		{Name: "Pi", Type: "cli", BaseURL: "pi", Model: "pi"},
		{Name: "test-model", Type: "cli", BaseURL: "codex", Model: "test-model"},
		{Name: "one/chat", Type: "cli", BaseURL: "pi", Model: "one/chat"},
		{Name: "two/chat", Type: "cli", BaseURL: "pi", Model: "two/chat"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveRoles([]Role{{Name: RoleChat, Model: "Codex"}}); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range e.ModelCards() {
		if c.Gone {
			t.Fatal(c)
		}
		found[c.Name] = true
	}
	if !found["Codex"] || found["Pi"] || !found["one/chat"] || !found["two/chat"] || !found["test-model"] || e.Role(RoleChat).Model != "Codex" {
		t.Fatal(found)
	}
}
