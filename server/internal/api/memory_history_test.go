package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMemoryHistoryPaginationAndSnapshot(t *testing.T) {
	s, st := testServer(t)
	if err := st.CreateMemoryArea("hist", "История", 90); err != nil {
		t.Fatal(err)
	}
	const repo = "/fixture/project"
	if err := st.SaveAgent(&store.Agent{Name: "station", Fingerprint: "test", State: store.AgentOK, Allowed: []string{"память"}}); err != nil {
		t.Fatal(err)
	}
	c, err := st.MemoryConsumer(store.ConsumerMCP, "Codex", repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetConsumerAreas(c.ID, []string{"hist"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 1; i <= 53; i++ {
		h := store.MemoryHistorySession{
			MemoryHistoryScope: store.MemoryHistoryScope{Device: "station", Fingerprint: "test", Agent: "Codex", Path: repo, Area: "hist", Consumer: c.ID},
			ExternalID:         fmt.Sprint(i), Updated: time.Now().UTC().Format(time.RFC3339Nano),
		}
		if _, err := st.AddMemoryHistory(ctx, h, []store.MemoryHistoryMessage{
			{ID: "first", Role: "assistant", Text: fmt.Sprintf("Синтетическое сообщение %d", i)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	owner := func(o *screenOptions) { o.history = true }
	first, err := s.buildScreenForPhone(memoryHistorySessions, "", "", 0, false, false, deskLayout, owner)
	if err != nil {
		t.Fatal(err)
	}
	var next string
	for _, c := range first.Components {
		for _, a := range c.Actions {
			if strings.HasPrefix(a.Target, memoryHistoryOlder) {
				next = a.Target
			}
		}
	}
	if next == "" || first.Storable {
		t.Fatalf("history pagination or private metadata: %q, storable %v", next, first.Storable)
	}
	older, err := s.buildScreenForPhone(next, "", "", 0, false, false, deskLayout, owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Components) != 1 || len(older.Components[0].Children) != 3 {
		t.Fatalf("older page: %v", older.Components)
	}
	for _, tc := range []struct {
		snapshot bool
		opts     []screenOpt
	}{
		{snapshot: true, opts: []screenOpt{owner}},
		{opts: []screenOpt{asGuest()}},
		{opts: []screenOpt{owner, asPrefetch()}},
	} {
		doc, err := s.buildScreenForPhone(memoryHistoryPrefix+"1", "", "", 0, false, tc.snapshot, tc.opts...)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Storable || len(doc.Components) != 0 {
			t.Fatalf("history escaped private view: %v", doc.Components)
		}
	}
}
