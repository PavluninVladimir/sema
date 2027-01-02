package engine

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMemoryCredentialIntake(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	ctx := context.Background()
	if err := e.CreateArea("fixture", "Fixture"); err != nil {
		t.Fatal(err)
	}
	const agent, path = "fixture-agent", "/test/fixture"
	origin := e.ExternalOrigin(agent, path)
	if err := st.SetConsumerAreas(origin.Consumer.ID, []string{"fixture"}); err != nil {
		t.Fatal(err)
	}
	origin = e.ExternalOrigin(agent, path)
	session, err := st.StartMemorySession(origin.Consumer.ID, agent, "")
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	secrets := []string{
		"recorded WireGuard value: " + key,
		"/ip hotspot user add name=guest password=\"fixture-pass\"",
		"/interface wireguard add private-key=synthetic-fixture",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nfixture-body\n-----END OPENSSH PRIVATE KEY-----",
	}
	for i, sample := range secrets {
		if _, err := e.Remember(ctx, origin, MemoryRecord{Kind: store.MemFact, Area: "fixture", Text: sample}); err == nil {
			t.Fatalf("secret fixture %d accepted as fact", i)
		}
		if err := e.noteAndFold(session, sample); err == nil {
			t.Fatalf("secret fixture %d accepted as session note", i)
		}
	}
	summary := "safe summary line\n" + strings.Join(secrets[:3], "\n")
	if err := e.SessionEnd(ctx, agent, path, session, summary, append(secrets, "safe observation")); err != nil {
		t.Fatal(err)
	}
	saved, err := st.MemorySession(session)
	if err != nil || saved.Summary != "safe summary line" {
		t.Fatal("summary contents failed safety check", err)
	}
	memories, err := st.MemoriesBySession(session)
	if err != nil || len(memories) != 1 || memories[0].Text != "safe observation" {
		t.Fatal("observations failed safety check", err)
	}
	if got := dropSecretLines("safe\n"+secrets[3], e); got != "" {
		t.Fatal("PEM block may remain in summary")
	}
	if kind := memoryCredentialKind("Use the vault for Hotspot passwords and WireGuard keys."); kind != "" {
		t.Fatal("ordinary instruction was classified as a value")
	}
}
