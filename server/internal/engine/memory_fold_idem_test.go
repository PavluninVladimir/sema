package engine

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Свёртка сводки повторяема: сбой между записью в память и заменой сводки
// не даёт второй записи и второго похода к модели.
func TestFoldIdempotentAfterFailure(t *testing.T) {
	fp := &fakeProvider{answer: "Коротко: чинили вёрстку и выкатили."}
	e, st := newMemoryTestEngine(t, "модель", fp)
	_ = e.SetRoleField(RoleMemory, "model", "модель")
	c, err := st.MemoryConsumer(store.ConsumerChat, "Сёма", "")
	if err != nil {
		t.Fatal(err)
	}
	sid, err := st.StartMemorySession(c.ID, "проба", "")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("реплика про работу с кодом\n", 400)
	if err := st.SetSessionSummary(sid, long); err != nil {
		t.Fatal(err)
	}
	w := &store.WorkItem{Kind: WorkSessionFold, Ref: strconv.FormatInt(sid, 10)}
	if err := e.handleSessionFold(context.Background(), w); err != nil {
		t.Fatalf("свёртка: %v", err)
	}
	// область «личное» ждёт подтверждения: считаем и принятые, и ждущие
	total := func() int {
		_, byKind := st.CountMemories()
		n := 0
		for _, v := range byKind {
			n += v
		}
		pending, _ := st.PendingMemories()
		return n + len(pending)
	}
	before := total()
	if before == 0 || fp.calls != 1 {
		t.Fatalf("свёртка не записалась: записей %d, вызовов %d", before, fp.calls)
	}
	// сбой после ответа модели и записи в память, но до замены сводки:
	// ключ ещё «делаю», заметка на месте, сводка прежняя, память записана
	if err := st.SetSessionSummary(sid, long); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OutsideStarted("fold:" + strconv.FormatInt(sid, 10)); err != nil {
		t.Fatal(err)
	}
	if err := st.NoteForAction("fold:"+strconv.FormatInt(sid, 10), fp.answer); err != nil {
		t.Fatal(err)
	}
	if err := e.handleSessionFold(context.Background(), w); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if after := total(); after != before {
		t.Fatalf("повтор положил вторую запись: было %d, стало %d", before, after)
	}
	if fp.calls != 1 {
		t.Fatalf("повтор снова сходил к модели: %d", fp.calls)
	}
	s, _ := st.MemorySession(sid)
	if !strings.HasPrefix(s.Summary, foldedMarkPrefix) {
		t.Fatal("сводка после повтора не свёрнута")
	}
}

func TestSessionFoldRetriesOversizeCachedAnswer(t *testing.T) {
	fp := &fakeProvider{answer: "этот ответ запрашивать не нужно"}
	e, st := newMemoryTestEngine(t, "модель", fp)
	c, err := st.MemoryConsumer(store.ConsumerChat, "Сёма", "")
	if err != nil {
		t.Fatal(err)
	}
	sid, err := st.StartMemorySession(c.ID, "проба", "")
	if err != nil {
		t.Fatal(err)
	}
	summary := strings.Repeat("ранние решения и действия\n", 280)
	if err := st.SetSessionSummary(sid, summary); err != nil {
		t.Fatal(err)
	}
	ref := strconv.FormatInt(sid, 10)
	key := "fold:" + ref
	first := strings.Repeat("а", e.MemorySetting(memMaxChars))
	second := strings.Repeat("б", 544)
	if _, err := st.OutsideStarted(key); err != nil {
		t.Fatal(err)
	}
	if err := st.NoteForAction(key, first+second); err != nil {
		t.Fatal(err)
	}
	work := &store.WorkItem{Kind: WorkSessionFold, Ref: ref}
	if err := e.handleSessionFold(t.Context(), work); err != nil {
		t.Fatalf("повтор свёртки использует сохранённый ответ длиной 2044: %v", err)
	}
	got, err := st.MemoriesBySession(sid)
	if err != nil || len(got) != 2 || got[0].Text != first || got[1].Text != second {
		t.Fatalf("свёртка сохранилась не целиком: записей %d, ошибка %v", len(got), err)
	}
	updated, err := st.MemorySession(sid)
	if err != nil || !strings.HasPrefix(updated.Summary, foldedMarkPrefix) || len([]rune(updated.Summary)) >= len([]rune(summary)) {
		t.Fatalf("сводка не стала короче: %v", err)
	}
	if fp.calls != 0 || st.OutsideNote(key) != "" {
		t.Fatal("повтор заново вызвал модель или не завершил свёртку")
	}
}
