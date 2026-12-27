package engine

import (
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strings"
	"testing"
)

func TestModuleSecretAccess(t *testing.T) {
	const name = "test-secret"
	const value = "synthetic-secret-value"
	for _, tc := range []struct {
		kind, grant string
		allow       bool
	}{
		{"token", name, true}, {"password", name, true}, {"other", name, true},
		{"token", "", false}, {"token", "different", false},
		{"future-kind", name, false}, {"vault-v3", name, false}, {"ssh", name, false},
		{"oauth", name, false}, {"messenger-bot", name, false},
	} {
		t.Run(tc.kind+"-"+tc.grant, func(t *testing.T) {
			e, st, _ := mcpTestEngine(t)
			if err := st.SaveSecret(&store.Secret{Name: name, Kind: tc.kind}, value); err != nil {
				t.Fatal(err)
			}
			m := &Module{Name: "test"}
			if tc.grant != "" {
				m.Granted = []string{tc.grant}
			}
			got, errTool := e.secretTool(m, "тест").Fn([]any{name})
			filled, errFill := e.moduleSecretFiller(m, "тест")(name)
			if tc.allow {
				if got != value || filled != value || errTool != nil || errFill != nil {
					t.Fatal("expected access")
				}
			} else {
				if errTool == nil || errFill == nil || got != nil || filled != "" {
					t.Fatal("expected denial at both entry points")
				}
				if strings.Contains(errTool.Error(), value) || strings.Contains(errFill.Error(), value) {
					t.Fatal("secret in error")
				}
			}
			logs, err := st.SecretLog(name, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(logs) != 2 {
				t.Fatalf("expected two audit entries, got %d", len(logs))
			}
			for _, entry := range logs {
				if entry.Granted != tc.allow || strings.Contains(entry.Note, value) {
					t.Fatal("incorrect audit")
				}
			}
		})
	}
}
