package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeskProviderAddress(t *testing.T) {
	s, _ := testServer(t)
	for _, desk := range []bool{false, true} {
		doc := Document{desk: desk}
		if err := s.buildProviderNew(&doc); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range doc.Components {
			if c.ID == "connect" {
				for _, f := range c.Fields {
					if f.Name == "base_url" && f.Type == "text" {
						found = true
					}
				}
			}
		}
		if found != desk {
			t.Fatalf("desk=%v, поле адреса=%v", desk, found)
		}
	}
	run := func(addr, key, id string) error {
		_, err := s.modelsActions(actionRequest{Action: "load_catalog", Params: map[string]string{"provider": "Свой адрес", "base_url": addr, "key": key, "custom_model": id}})
		return err
	}
	for _, raw := range []string{"", "localhost", "file:///tmp", "https://user:pw@example.org", "http://example.org/v1?api_key=no", "https://example.org/#a"} {
		if run(raw, "", "test") == nil {
			t.Fatalf("invalid address %s", raw)
		}
	}
	mock := func(auth, id string) string {
		sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != auth {
				t.Error("wrong endpoint or shared secret")
			}
			fmt.Fprintf(w, `{"data":[{"id":"%s"}]}`, id)
		}))
		t.Cleanup(sv.Close)
		return sv.URL + "/v1"
	}
	a, b := mock("Bearer test-key", "local-abc"), mock("", "local-xyz")
	if err := run(a+"/models", "test-key", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.modelsActions(actionRequest{Action: "load_catalog", Params: map[string]string{"provider": "Свой адрес", "base_url": b + "/", "provider_label": "Без авторизации"}}); err != nil {
		t.Fatal(err)
	}
	if err := run("http://127.0.0.1:1/v1", "", "manual-abc"); err != nil {
		t.Fatal(err)
	}
	var named bool
	for _, p := range s.providerInfos(s.eng.ModelCards()) {
		if p.Conf.BaseURL == b {
			named = true
			if p.title() != "Без авторизации" || len(p.Cards) != 1 || p.Cards[0].Problem != "" || p.Cards[0].Trusted || !strings.Contains(s.providerCaption(p), "ключ не задан") {
				t.Fatal(p.title(), len(p.Cards), s.providerCaption(p))
			}
		}
	}
	if !named {
		t.Fatal("missing provider")
	}
	names := strings.Join(s.eng.ProviderNames(), ",")
	for _, name := range []string{"local-abc", "local-xyz", "manual-abc"} {
		if !strings.Contains(names, name) {
			t.Fatal(names)
		}
	}
}

func TestDeskLocalProviderIdentity(t *testing.T) {
	s, _ := testServer(t)
	// testServer supplies a standalone localhost model to bypass onboarding.
	if err := s.eng.RemoveProviderConnection("на этой машине"); err != nil {
		t.Fatal(err)
	}
	const secret = "fixture-private-test-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("catalog request lost its API key")
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"chat-one"},{"id":"chat-two"},{"id":"embed-three"}]}`)
	}))
	defer server.Close()
	base := server.URL + "/v1"
	// Simulate the old, unnamed custom connection. It must not be re-created.
	target, err := s.execute(actionRequest{Action: "load_catalog", Params: map[string]string{"provider": "Свой адрес", "base_url": base, "key": secret}})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, p := range s.eng.Providers() {
		if p.BaseURL == base {
			id = p.Name
		}
	}
	if id == "" || target != providerAddr(id, providerTabKey) {
		t.Fatal(id, target)
	}
	check := func(title string) {
		t.Helper()
		n := 0
		for _, p := range s.providerInfos(s.eng.ModelCards()) {
			if p.Group == "на этой машине" {
				t.Fatal("unexpected extra local provider")
			}
			if p.Group != id {
				continue
			}
			n++
			if len(p.Cards) != 3 || p.title() != title || !strings.Contains(s.providerCaption(p), "ключ задан") {
				t.Fatal(p.title(), len(p.Cards), s.providerCaption(p))
			}
			for _, m := range p.Cards {
				if m.Trusted || !m.HasKey || modelProviderTitle(m) != title {
					t.Fatal(m.Name, m.HasKey, m.Trusted, modelProviderTitle(m))
				}
			}
		}
		if n != 1 {
			t.Fatal(n)
		}
		for _, screen := range []string{modelsScreen + "~" + modelsTabProviders, target, modelsScreen + "~list", entityAddr(modelsScreen, modelsNew, "")} {
			doc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(doc)
			if err != nil || !strings.Contains(string(data), title) || strings.Contains(string(data), secret) {
				t.Fatalf("wrong provider display or leaked key on %s", screen)
			}
			if screen == target && (strings.Contains(string(data), "ключ не нужен") || !strings.Contains(string(data), "set_provider_key") || !strings.Contains(string(data), "set_provider_label")) {
				t.Fatal("missing provider controls")
			}
		}
	}
	check(id)
	if _, err := s.execute(actionRequest{Action: "set_provider_label", Target: id, Params: map[string]string{"provider_label": "oMLX"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.execute(actionRequest{Action: "connect_provider_models", Target: id}); err != nil {
		t.Fatal(err)
	}
	check("oMLX")
	if _, err := s.execute(actionRequest{Action: "set_provider_label", Target: id, Params: map[string]string{"provider_label": "OpenAI"}}); err == nil {
		t.Fatal("another provider name reused")
	}
	if _, err := s.execute(actionRequest{Action: "load_catalog", Params: map[string]string{"provider": "Свой адрес", "base_url": base + "/models", "provider_label": "Local API"}}); err != nil {
		t.Fatal(err)
	}
	check("Local API")
}

func TestDeskProvidersFineForms(t *testing.T) {
	s, _ := testServer(t)
	screen := modelsScreen + "~" + modelsTabProviders
	open := func() map[string]Component {
		t.Helper()
		doc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		forms := map[string]Component{}
		var walk func([]Component)
		walk = func(cs []Component) {
			for _, c := range cs {
				if c.Submit != nil && len(c.Fields) == 1 {
					forms[c.Fields[0].Name] = c
				}
				walk(c.Children)
			}
		}
		for _, sec := range doc.Components {
			if sec.ID == rareID {
				if !sec.Collapsed || sec.Lazy != "" || sec.Deferred {
					t.Fatal("not a native expandable section")
				}
				walk(sec.Children)
			}
		}
		return forms
	}
	forms := open()
	values := map[string]string{"words": "batch, tool", "max_output": "4096"}
	for key, val := range values {
		c, ok := forms[key]
		if !ok {
			t.Fatalf("missing field %s", key)
		}
		if _, err := s.execute(actionRequest{Action: c.Submit.Action, Target: c.Submit.Target, Params: map[string]string{key: val}}); err != nil {
			t.Fatal(err)
		}
	}
	after := open()
	for k, v := range values {
		if after[k].Fields[0].Value != v {
			t.Fatal("not saved", k, after[k].Fields[0].Value)
		}
	}
	web, err := s.buildScreen(screen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range web.Components {
		if sec.ID == rareID && (sec.Lazy != rareID || len(sec.Children) != 0) {
			t.Fatal("web should stay lazy")
		}
	}
}
