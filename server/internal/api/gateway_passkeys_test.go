package api

import (
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/auth"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDualGatewayHost(t *testing.T) {
	fx := secretsAgentsFix(t)
	s, st := fx.S, fx.St
	for k, v := range map[string]string{auth.SettingRPID: "sema.local", auth.SettingOrigin: "https://sema.local:8443", auth.SettingLocalOpen: "false"} {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddPasskey("Mac", "{}", "sema.local"); err != nil {
		t.Fatal(err)
	}
	set := func(host string) error {
		_, err := s.agentsActions(actionRequest{Action: "set_gateway", Params: map[string]string{"gateway": "sema.example.org:8767", "gateway_host": host}})
		return err
	}
	if err := set("Sema.Example.Org"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"sema.local", "https://sema.example.org", "sema.example.org:8767", "foo.com/a", "127.0.0.1", "co.uk", "*.example.org", "user@foo.com"} {
		if err := set(bad); err == nil {
			t.Fatal("принят", bad)
		}
	}
	state := func(host, rp string, wantCount int) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://"+host+"/api/auth/state", nil)
		r.Header.Set("X-Forwarded-Host", "sema.example.org")
		w := httptest.NewRecorder()
		s.handleAuthState(w, r)
		var got struct {
			RPID, Origin           string
			CanRegister, OtherKeys bool
			Passkeys               int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.RPID != rp || got.CanRegister {
			t.Fatalf("%s: %+v", host, got)
		}
		if wantCount >= 0 && (got.Passkeys != wantCount || got.Origin != "https://sema.example.org" || !got.OtherKeys) {
			t.Fatalf("вход с телефона: %+v", got)
		}
	}
	state("sema.example.org", "sema.example.org", 0)
	state("sema.local:8443", "sema.local", -1)
	state("sema.example.org.evil.test", "sema.local", -1)
	if _, err := st.AddPasskey("iPhone", "{}", "sema.example.org"); err != nil {
		t.Fatal(err)
	}
	state("sema.example.org:443", "sema.example.org", 1)
	if err := set(""); err != nil {
		t.Fatal(err)
	}
	state("sema.example.org", "sema.local", -1)
	if err := set("sema.example.org"); err != nil {
		t.Fatal(err)
	}
	g, _ := s.eng.GatewayAgent()
	g.Allowed = nil
	if err := st.SaveAgent(g); err != nil {
		t.Fatal(err)
	}
	state("sema.example.org", "sema.local", -1)
	if err := st.DeleteAgent(g.Name); err != nil {
		t.Fatal(err)
	}
	if err := set("sema.example.org"); err == nil {
		t.Fatal("обычный агент не может включить вход")
	}
}

func TestDualSignedLogin(t *testing.T) {
	fx := secretsAgentsFix(t)
	s, st := fx.S, fx.St
	for k, v := range map[string]string{auth.SettingRPID: "sema.local", auth.SettingOrigin: "https://sema.local:8443", "agents.gateway_host": "sema.example.org", auth.SettingLocalOpen: "false"} {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ rp, origin string }{{"sema.local", "https://sema.local:8443"}, {"sema.example.org", "https://sema.example.org"}} {
		key := newSoftKey(t)
		if _, err := st.AddPasskey(tc.rp, key.credentialJSON(t), tc.rp); err != nil {
			t.Fatal(err)
		}
		post := func(path, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", tc.origin+"/api/auth/login/"+path, strings.NewReader(body))
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Forwarded-For", "203.0.113.1")
			return serve(s, r)
		}
		for _, origin := range []string{"https://unrelated.example.org", tc.origin} {
			w := post("begin", "")
			var got struct {
				Ceremony string
				Options  struct {
					PublicKey struct{ Challenge, RPID string }
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Options.PublicKey.RPID != tc.rp {
				t.Fatalf("%s begin %d %s", tc.rp, w.Code, w.Body.String())
			}
			body := key.assertion(t, tc.rp, origin, got.Options.PublicKey.Challenge, false)
			w = post("finish?ceremony="+got.Ceremony, body)
			if origin == tc.origin {
				if w.Code != 200 || sessionCookie(w) == "" {
					t.Fatalf("%s finish %d %s", tc.rp, w.Code, w.Body.String())
				}
			} else if w.Code != 401 || sessionCookie(w) != "" {
				t.Fatal("чужой origin принят")
			}
		}
	}
}
