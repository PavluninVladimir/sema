package api

import (
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestFederationScreens(t *testing.T) {
	s, st := testServer(t)
	call := func(a string, p map[string]string) (string, error) {
		return s.execute(actionRequest{Action: a, Params: p})
	}
	if _, err := call("fed1_newgroup", map[string]string{"title": "Test"}); err == nil {
		t.Fatal("disabled")
	}
	if _, err := s.eng.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	if _, err := call("set_federation", map[string]string{"federation": "true"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAgent(&store.Agent{Name: "machine", Fingerprint: "ab", State: store.AgentOK, Can: []string{"обмен"}, Allowed: []string{"обмен"}}); err != nil {
		t.Fatal(err)
	}
	group, err := s.eng.Federation().NewGroup("Test")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 13; i++ {
		d, e := s.buildScreen(fedAddr(strconv.Itoa(i)), "", "", 0)
		if e != nil || d.Heading != fedTitles[i] || len(d.Components) == 0 {
			t.Fatalf("screen %d %v %#v", i, e, d)
		}
		if len(d.ToolbarMenu) > 0 {
			t.Fatal("hidden toolbar", i)
		}
		seen := map[string]bool{}
		for _, c := range d.Components {
			if len(c.Menu) > 0 {
				t.Fatal("hidden action", i)
			}
			for _, a := range c.Actions {
				if a.Action == "$goto" {
					seen[a.Target] = true
				}
			}
		}
		if i == 1 {
			for tab := 2; tab <= 13; tab++ {
				if !seen[fedAddr(strconv.Itoa(tab))] {
					t.Fatal("missing destination", tab)
				}
			}
		}
		if web := toScreen(d); web.Title != d.Heading || web.Addr != d.Screen {
			t.Fatal("web", i)
		}
		if _, e = json.Marshal(d); e != nil {
			t.Fatal(e)
		}
	}
	if _, err := call("fed2_newgroup", nil); err == nil {
		t.Fatal("future version")
	}
	addr, err := call("fed1_invite", map[string]string{"agent": "machine", "group": group})
	if err != nil {
		t.Fatal(err)
	}
	code := s.fedInvite.Code
	for _, want := range []bool{true, false} {
		d, e := s.buildScreen(addr, "", "", 0)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, c := range d.Components {
			for _, a := range c.Actions {
				if c.Type == "button" && a.Action == "fed1_withdraw" && a.Style == "destructive" && a.Confirm != "" {
					found = true
				}
			}
		}
		if !found {
			t.Fatal("missing visible withdrawal")
		}
		b, _ := json.Marshal(d)
		if strings.Contains(string(b), code) != want {
			t.Fatal("invite disclosure", want)
		}
	}
}

func TestFederationDirectAction(t *testing.T) {
	s, _ := testServer(t)
	for _, addr := range []string{"127.0.0.1:8080", "192.0.2.5:8080"} {
		for _, action := range []string{"fed1_newgroup", "fed1_send", "fed1_approve", "fed2_rule"} {
			r := doRequest(s, "POST", "/api/action", `{"action":"`+action+`","params":{"title":"Test"}}`, addr, "")
			if r.Code < 400 {
				t.Fatal(addr, action, r.Code)
			}
		}
	}
}

func TestFederationDisabledWebAndDesk(t *testing.T) {
	s, st := testServer(t)
	const addr = "127.0.0.1:5000"
	web := fromBrowser("POST", "/do", "screen=settings%3Aagents~federation-4&action=fed1_newgroup&title=Test", "", true)
	web.RemoteAddr = addr
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, web)
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	token := "sema_d_" + strings.Repeat("x7", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	d := doRequest(s, "POST", "/api/action", `{"screen":"settings:agents~federation-4","action":"fed1_newgroup","params":{"title":"Test"}}`, addr, token)
	for name, r := range map[string]*httptest.ResponseRecorder{"Web": w, "Desk": d} {
		t.Log(name, r.Code)
		if r.Code != 403 || strings.TrimSpace(r.Body.String()) != store.ErrFederation.Error() {
			t.Errorf("%s %d %.150s", name, r.Code, r.Body.String())
		}
	}
	if err := st.SetSetting("agents.federation", "true"); err != nil {
		t.Fatal(err)
	}
	if len(s.eng.Federation().View().Groups) != 0 {
		t.Fatal("создана группа при выключенном обмене")
	}
}

func TestFederationAgentCompatibility(t *testing.T) {
	s, st := testServer(t)
	check := func(want bool) {
		t.Helper()
		doc, err := s.buildScreen(agentsScreen, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		has := func(cs []Component) bool {
			for _, c := range cs {
				for _, a := range c.Actions {
					if a.Target == exchangeScreen {
						return true
					}
				}
			}
			return false
		}
		if has(doc.Components) != want || (!want && !has(rareBody(t, s, agentsScreen))) {
			t.Fatal("нет перехода к обмену", want)
		}
		page, err := s.buildScreen(exchangeScreen, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"federation", "development_enabled"} {
			form := rareFormOf(page.Components, name)
			if form == nil || form.Submit == nil {
				t.Fatal(name)
			}
		}
	}
	a := &store.Agent{Name: "local", State: store.AgentOK, Can: []string{"память"}}
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	check(false)
	a.Can = append(a.Can, "обмен")
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	check(true)
	for _, key := range []string{"agents.federation", "agents.development_enabled"} {
		if err := st.SetSetting(key, "true"); err != nil {
			t.Fatal(err)
		}
	}
	a.Can = nil
	if err := st.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	check(true)
}
