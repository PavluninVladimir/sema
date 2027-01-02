package engine

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/embed"
)

func TestModelSettingsTransfer(t *testing.T) {
	source, sourceStore := newTestEngine(t, "", nil)
	target, targetStore := newTestEngine(t, "", nil)
	cloud := ModelConf{Name: "transfer-cloud", Type: "openai", BaseURL: "https://api.openai.com/v1",
		Model: "gpt-4.1", APIKey: "test-source-model-key", Trusted: true}
	unavailable := []ModelConf{
		{Name: "transfer-local", Type: "openai", BaseURL: "http://127.0.0.1:8080/v1", Model: "local", APIKey: "test-local-key"},
		{Name: "transfer-private", Type: "openai", BaseURL: "https://10.2.3.4/v1", Model: "local"},
		{Name: "transfer-custom", Type: "openai", BaseURL: "https://name.example/v1", Model: "local"},
	}
	for _, m := range append([]ModelConf{cloud}, unavailable...) {
		if err := source.AddModel(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.SaveRoles([]Role{{Name: RoleChat, Model: cloud.Name, Spare: roleNoneName, Timeout: 90, Last: "history"},
		{Name: RoleFilter, Model: unavailable[0].Name, Spare: roleNoneName, Timeout: 90}}); err != nil {
		t.Fatal(err)
	}
	if err := source.SetActiveProvider(cloud.Name); err != nil {
		t.Fatal(err)
	}
	if err := sourceStore.SetSetting(modelsMaxOutputKey, "2048"); err != nil {
		t.Fatal(err)
	}

	packet, err := source.ExportModelSettings(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"test-source-model-key", "test-local-key", "127.0.0.1", "10.2.3.4", "history", "trusted", "api_key"} {
		if bytes.Contains(packet, []byte(forbidden)) {
			t.Fatalf("secret or local state in packet: %s", forbidden)
		}
	}
	again, err := source.ExportModelSettings(false)
	if err != nil || !bytes.Equal(again, packet) {
		t.Fatalf("export is not deterministic: %v", err)
	}
	before := targetStore.Setting(modelsKey, "")
	lines, err := target.PreviewModelSettings(packet)
	if err != nil || !strings.Contains(strings.Join(lines, "\n"), "Пропущенные") || targetStore.Setting(modelsKey, "") != before {
		t.Fatalf("preview = %q, err = %v", lines, err)
	}
	if err := target.ApplyModelSettings(packet, false); err != nil {
		t.Fatal(err)
	}
	if target.ActiveProvider() != cloud.Name || !target.hasProvider(cloud.Name) || target.maxOutTokens() != 2048 {
		t.Fatal("configured route, runtime provider, or token limit missing")
	}
	c, ok := target.modelConfOf(cloud.Name)
	if !ok || c.Trusted || c.APIKey != "" || target.Role(RoleChat).Model != cloud.Name || target.Role(RoleChat).Last != "" {
		t.Fatal("model and role were merged incorrectly")
	}
	for _, c := range unavailable {
		if target.hasProvider(c.Name) {
			t.Fatalf("unavailable model was activated: %s", c.Name)
		}
	}

	if err := source.RememberModelSettingsBaseline(packet); err != nil {
		t.Fatal(err)
	}
	if err := target.SetRoleField(RoleChat, "timeout", "55"); err != nil {
		t.Fatal(err)
	}
	returning, err := target.ExportModelSettings(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.ApplyModelSettings(returning, false); err != nil {
		t.Fatal(err)
	}
	if got := source.Role(RoleChat); got.Timeout != 55 || got.Last != "history" {
		t.Fatalf("returned role = %+v", got)
	}
	if err := source.ResetModelSettingsBaseline(); err != nil {
		t.Fatal(err)
	}
	if err := source.ApplyModelSettings(packet, false); err != nil {
		t.Fatal(err)
	}
	if source.Role(RoleChat).Timeout != 55 {
		t.Fatal("a new pairing overwrote local role")
	}
}

func TestModelSettingsKeys(t *testing.T) {
	source, _ := newTestEngine(t, "", nil)
	model := ModelConf{Name: "transfer-cloud", Type: "openai", BaseURL: "https://api.openai.com/v1",
		Model: "test-source", APIKey: "test-source-key"}
	if err := source.AddModel(model); err != nil {
		t.Fatal(err)
	}
	if err := source.SetProviderKey("OpenAI", "test-source-provider-key"); err != nil {
		t.Fatal(err)
	}
	custom := ModelConf{Name: "custom-model", Type: "openai", BaseURL: "https://gateway.example/v1",
		Model: "custom", APIKey: "test-custom-model-key"}
	if err := source.AddModel(custom); err != nil {
		t.Fatal(err)
	}
	customProvider := ProviderConf{Name: "custom-provider", Kind: custom.Type, BaseURL: custom.BaseURL}
	if err := source.AddProvider(customProvider); err != nil {
		t.Fatal(err)
	}
	if err := source.SetProviderKey(customProvider.Name, "test-custom-provider-key"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := source.ExportModelSettings(true)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(snapshot, []byte("test-custom-")) {
		t.Fatal("snapshot includes a key for a nonstandard endpoint")
	}

	t.Run("requires consent", func(t *testing.T) {
		target, _ := newTestEngine(t, "", nil)
		lines, err := target.PreviewModelSettings(snapshot)
		if err != nil || strings.Contains(strings.Join(lines, "\n"), "test-source") {
			t.Fatalf("preview = %v, err = %v", lines, err)
		}
		if err := target.ApplyModelSettings(snapshot, false); err != nil {
			t.Fatal(err)
		}
		local, ok := target.modelConfOf(model.Name)
		if !ok || local.APIKey != "" || target.ProviderKey("OpenAI") != "" {
			t.Fatal("received credentials without consent")
		}
	})
	t.Run("writes both types encrypted", func(t *testing.T) {
		target, st := newTestEngine(t, "", nil)
		if err := target.ApplyModelSettings(snapshot, true); err != nil {
			t.Fatal(err)
		}
		local, ok := target.modelConfOf(model.Name)
		if !ok || local.APIKey != model.APIKey || target.ProviderKey("OpenAI") != "test-source-provider-key" ||
			strings.Contains(st.Setting(modelsKey, ""), "test-source-key") {
			t.Fatal("credentials were not imported securely")
		}
	})
	t.Run("preserves destination and credentials on conflict", func(t *testing.T) {
		target, _ := newTestEngine(t, "", nil)
		localModel := model
		localModel.BaseURL, localModel.APIKey = "https://openrouter.ai/api/v1", "test-other-model-key"
		if err := target.AddModel(localModel); err != nil {
			t.Fatal(err)
		}
		if err := target.SetProviderKey("OpenAI", "test-other-provider-key"); err != nil {
			t.Fatal(err)
		}
		if err := target.ApplyModelSettings(snapshot, true); err != nil {
			t.Fatal(err)
		}
		local, _ := target.modelConfOf(model.Name)
		if local.BaseURL != localModel.BaseURL || local.APIKey != localModel.APIKey || target.ProviderKey("OpenAI") != "test-other-provider-key" {
			t.Fatal("local credentials or endpoint changed")
		}
	})
}

func TestModelInvocationBinding(t *testing.T) {
	left, _ := newTestEngine(t, "", nil)
	right, _ := newTestEngine(t, "", nil)
	bindingModel := ModelConf{Name: "test-model", Type: "openai", BaseURL: "https://api.openai.com/v1", Model: "gpt-4.1"}
	for i, e := range []*Engine{left, right} {
		c := bindingModel
		c.APIKey = []string{"left-local-key", "right-local-key"}[i]
		if err := e.AddModel(c); err != nil {
			t.Fatal(err)
		}
		e.setProvider(c.Name, &fakeProvider{})
	}
	check := left.ModelInvocationBinding(bindingModel.Name)
	if check == "" || check != right.ModelInvocationBinding(bindingModel.Name) {
		t.Fatal("same configured model resolves to different bindings")
	}
	c := bindingModel
	c.BaseURL = "https://openrouter.ai/api/v1"
	if err := right.saveUserModels([]ModelConf{c}); err != nil {
		t.Fatal(err)
	}
	if next := right.ModelInvocationBinding(c.Name); next == "" || next == check {
		t.Fatal("changing the address did not change the binding")
	}
	c.BaseURL = "https://127.0.0.1/v1"
	if err := right.saveUserModels([]ModelConf{c}); err != nil {
		t.Fatal(err)
	}
	if next := right.ModelInvocationBinding(c.Name); next != "" {
		t.Fatal("local endpoint has a transferable binding")
	}

	left.embedder = embed.New("https://api.openai.com/v1", "text-embedding-3-small", "left-embed-key")
	right.embedder = embed.New("https://api.openai.com/v1", "text-embedding-3-small", "right-embed-key")
	vector := left.ModelInvocationBinding("embed")
	if vector == "" || vector != right.ModelInvocationBinding("embed") {
		t.Fatal("same embedding model resolves to different bindings")
	}
	right.embedder = embed.New("https://api.openai.com/v1", "text-embedding-3-large", "right-embed-key")
	if next := right.ModelInvocationBinding("embed"); next == "" || next == vector {
		t.Fatal("changing the embedding model did not change the binding")
	}
}
