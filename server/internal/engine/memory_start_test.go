package engine

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strings"
	"testing"
)

func TestMemoryEmptyStartupAndRevocation(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	if a, err := st.MemoryAreas(); err != nil || len(a) != 0 {
		t.Fatal("unexpected areas", a, err)
	}
	if len(e.ChatConsumer().Areas) != 0 {
		t.Fatal("unexpected grants")
	}
	if err := e.CreateArea("книги", "Книги"); err != nil {
		t.Fatal(err)
	}
	c := e.ChatConsumer()
	if !c.Has("книги") {
		t.Fatal(c)
	}
	if err := st.SetConsumerAreas(c.ID, nil); err != nil {
		t.Fatal(err)
	}
	e.ensureMemorySeed()
	if n := len(e.ChatConsumer().Areas); n != 0 {
		t.Fatal("restored a revoked grant", n)
	}
	if items, err := st.MemoryAreas(); err != nil || len(items) != 1 || items[0].Name != "книги" {
		t.Fatal(err, items)
	}
	if n := e.SuggestPitfall(context.Background(), Origin{Consumer: e.ChatConsumer()}, []string{strings.Repeat("src/main.rs:22 ", 10)}); n != 0 {
		t.Fatal(n)
	}
}
func TestMemoryDeletedAreaDuringSession(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	c, err := st.MemoryConsumer(store.ConsumerMCP, "Демо", "/example")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetConsumerAreas(c.ID, []string{"нет такой области"}); err != nil {
		t.Fatal(err)
	}
	id, err := st.StartMemorySession(c.ID, "тест", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.EndMemorySession(id, strings.Repeat("Встреча запланирована на понедельник. ", 15)); err != nil {
		t.Fatal(err)
	}
	if n := e.crystallize(context.Background()); n != 0 {
		t.Fatal(n)
	}
}
