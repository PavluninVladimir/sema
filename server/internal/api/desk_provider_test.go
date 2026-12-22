package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeskProviderAddress(t *testing.T) {
	s, _ := testServer(t)
	var doc Document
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
	if !found {
		t.Fatal("missing address")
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
	if err := run(b+"/", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := run("http://127.0.0.1:1/v1", "", "manual-abc"); err != nil {
		t.Fatal(err)
	}
	names := strings.Join(s.eng.ProviderNames(), ",")
	for _, name := range []string{"local-abc", "local-xyz", "manual-abc"} {
		if !strings.Contains(names, name) {
			t.Fatal(names)
		}
	}
}
