package auth

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDualSiteCeremonies(t *testing.T) {
	a, st := semaWithPhrase(t)
	if err := st.SetSetting(SettingRPID, "sema.local"); err != nil {
		t.Fatal(err)
	}
	ключ(t, a, "Mac", "sema.local", 1)
	ключ(t, a, "iPhone", "sema.example.org", 2)
	ключ(t, a, "legacy", "", 3)
	local, remote := a.LocalSite(), a.GatewaySite("sema.example.org")
	if keys := remote.ownerKeys(true, true).creds; len(keys) != 1 || keys[0].ID[0] != 2 {
		t.Fatal("неверный список ключей шлюза")
	}
	if keys := local.ownerKeys(true, true).creds; len(keys) != 2 {
		t.Fatal("локальные ключи потеряны")
	}
	w, err := remote.webauthn()
	if err != nil || len(w.Config.RPOrigins) != 1 || w.Config.RPOrigins[0] != "https://sema.example.org" {
		t.Fatal("неверный origin шлюза", err)
	}
	_, id, err := remote.BeginLogin()
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://sema.local:8443/", nil)
	if _, _, err = local.FinishLogin(id, r); err == nil || !strings.Contains(err.Error(), "церемония") {
		t.Fatalf("чужой вход: %v", err)
	}
	_, id, err = local.BeginRegistration("Mac")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = remote.FinishRegistration(id, "", r); err == nil || !strings.Contains(err.Error(), "церемония") {
		t.Fatalf("чужая регистрация: %v", err)
	}
}
