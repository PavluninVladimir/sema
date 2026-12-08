package store

import (
	"strings"
	"testing"
)

func TestMemoryListReadsInDisplayOrderWithoutSorting(t *testing.T) {
	st := testStore(t)
	for _, kind := range []string{MemFact, MemCrystal, MemLesson, MemFact, MemObservation} {
		if _, err := st.SaveMemory(&Memory{Kind: kind, Text: "запись " + kind, Agent: "тест"}); err != nil {
			t.Fatal(err)
		}
	}
	trace := TraceSQL()
	trace.Keep = true
	records, err := st.Memories("", "", 4)
	trace.Stop()
	if err != nil || len(records) != 4 {
		t.Fatalf("список памяти: %v, %v", records, err)
	}
	for i, want := range []string{MemLesson, MemFact, MemFact, MemCrystal} {
		if records[i].Kind != want {
			t.Fatalf("место %d: получили %q, ожидалось %q", i, records[i].Kind, want)
		}
	}
	if records[1].ID <= records[2].ID {
		t.Fatal("факты должны идти от новых к старым")
	}
	queries := trace.Queries()
	if len(queries) != 1 {
		t.Fatalf("загрузка списка выполнила %d SQL-запросов", len(queries))
	}
	plan := strings.Join(queryPlan(t, st, queries[0], 4), "\n")
	if !strings.Contains(plan, "idx_memories_list_order") || strings.Contains(plan, "ORDER BY") {
		t.Errorf("SQLite сортирует записи перед ограничением списка: %s", plan)
	}
}
