package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMemoryListReadsVersionsInOneQuery(t *testing.T) {
	s, st := testServer(t)
	add := func(m *store.Memory) int64 {
		t.Helper()
		id, err := st.SaveMemory(m)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	for i := 0; i < 10; i++ {
		old := add(&store.Memory{Kind: store.MemFact, Text: fmt.Sprintf("версия до правки %d", i), Agent: "тест"})
		add(&store.Memory{Kind: store.MemFact, Text: fmt.Sprintf("версия после правки %d", i), Agent: "тест", Supersedes: old})
	}
	add(&store.Memory{Kind: store.MemFact, Text: "запись ждёт подтверждения", Status: store.MemPending, Agent: "тест"})

	doc := &Document{}
	trace := store.TraceSQL()
	trace.Keep = true
	err := s.buildMemory(doc, "", 15, "")
	trace.Stop()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"версия до правки 0", "версия до правки 9", "История версий", "Ждут вашего решения · 1", "Забыть все 1 ждущих записей"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("экран потерял %q", want)
		}
	}
	var individual, batches, pending int
	for _, query := range trace.Queries() {
		switch {
		case strings.Contains(query, "FROM memories WHERE id ="):
			individual++
		case strings.Contains(query, "WITH RECURSIVE previous"):
			batches++
		case strings.Contains(query, "status = 'pending'"):
			pending++
			if !strings.Contains(query, "COUNT(*)") {
				t.Errorf("для счётчика прочитаны полные записи: %s", query)
			}
		}
	}
	t.Logf("SQL при открытии записей памяти: %d запросов", trace.Stats().N)
	if individual != 0 || batches != 1 || pending != 1 {
		t.Fatalf("запросов истории по одному: %d, пачкой: %d, ожидающих: %d (всего %d)", individual, batches, pending, trace.Stats().N)
	}
}
