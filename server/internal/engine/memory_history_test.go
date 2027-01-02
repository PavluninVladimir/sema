package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMemoryHistoryAuthorizationImportAndReview(t *testing.T) {
	e, st := newMemoryTestEngine(t, "unused", &fakeProvider{answer: "unused"})
	const folder = "/projects/test"
	const area = "history-test"
	if err := st.CreateMemoryArea(area, "History test", 90); err != nil {
		t.Fatal(err)
	}
	c, err := st.MemoryConsumer(store.ConsumerMCP, "pi", folder)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetConsumerAreas(c.ID, []string{area}); err != nil {
		t.Fatal(err)
	}
	if err = st.SaveAgent(&store.Agent{Name: "station", Fingerprint: "fp-test", State: store.AgentOK, Allowed: []string{CanMemory}}); err != nil {
		t.Fatal(err)
	}
	wire := &link{agent: "station", fingerprint: "fp-test"}
	ctx := context.WithValue(context.Background(), executorLinkKey{}, wire)
	req := historyRequest{Op: "preflight", Path: folder, Agent: "Pi", Model: "local", Session: "fixture"}
	call := func(ctx context.Context, req historyRequest) (any, error) {
		t.Helper()
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return e.handleAgentAsk(ctx, "station", memoryHistoryRPC, raw)
	}
	ticket := func() string {
		t.Helper()
		result, err := call(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]string)["ticket"]
	}
	if _, err := call(context.Background(), req); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("unpaired: %v", err)
	}
	scopeArea, _ := st.MemoryArea(area)
	scopeArea.Confirm = store.ConfirmAsk
	if err := st.SaveMemoryArea(scopeArea); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, req); !errors.Is(err, errHistoryConfirm) {
		t.Fatalf("ask: %v", err)
	}
	pending, err := st.MemoryHistoryPending(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending: %v %v", pending, err)
	}
	if err = st.ApproveMemoryHistory(ctx, pending[0].ID); err != nil {
		t.Fatal(err)
	}
	token := ticket()
	if err = st.SetConsumerAreas(c.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, historyRequest{Op: "import", Ticket: token}); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("revoked: %v", err)
	}
	if err = st.SetConsumerAreas(c.ID, []string{area}); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, historyRequest{Op: "import", Ticket: token}); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("replayed: %v", err)
	}
	req.Path = folder + "/isolated"
	if _, err = st.MemoryConsumer(store.ConsumerMCP, "pi", req.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, req); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("closer ungranted: %v", err)
	}
	req.Path = folder
	stamp := time.Now().UTC().Format(time.RFC3339)
	push := historyRequest{Op: "import", Ticket: ticket(), Messages: []store.MemoryHistoryMessage{
		{ID: "visible", Role: "assistant", Text: "Результат: ПРОВЕРКА выполнена.\n\nУрок: сохранить исходную ссылку.", At: stamp},
		{ID: "completed", Role: "action", Text: "cargo.test · выполнено", At: stamp},
		{ID: "excluded", Role: "assistant", Text: "<think>not public</think>", At: stamp},
		{ID: "secret", Role: "user", Text: "password=Fixture-credential-42", At: stamp},
	}}
	other := context.WithValue(context.Background(), executorLinkKey{}, &link{agent: "station", fingerprint: "fp-test"})
	if _, err = call(other, push); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("other connection: %v", err)
	}
	result, err := call(ctx, push)
	if err != nil {
		t.Fatal(err)
	}
	got := result.(map[string]any)
	if got["accepted"] != true || got["stored"] != 2 || got["skipped"] != 2 {
		t.Fatalf("bad ACK: %#v", got)
	}
	push.Ticket = ticket()
	if result, err = call(ctx, push); err != nil || result.(map[string]any)["duplicates"] != 2 {
		t.Fatalf("dedupe: %v %v", result, err)
	}
	list, err := st.MemoryHistorySessions(ctx, 100)
	if err != nil || len(list) != 1 {
		t.Fatalf("sessions: %v %v", list, err)
	}
	h, err := st.MemoryHistorySession(ctx, list[0].ID)
	if err != nil || h.Agent != "pi" {
		t.Fatalf("consumer scope: %#v %v", h, err)
	}
	if results, err := st.MemoryHistorySearch(ctx, h, "проверка", 0, 10); err != nil || len(results) != 1 || results[0].ID != "visible" {
		t.Fatalf("search: %v %v", results, err)
	}
	if n, err := e.ReviewMemoryHistory(ctx, h.ID); err != nil || n < 3 {
		t.Fatalf("history review: %d %v", n, err)
	}
	proposals, err := st.MemoryHistoryCandidates(ctx, h)
	if err != nil || len(proposals) < 3 {
		t.Fatalf("proposals: %v %v", proposals, err)
	}
	var p store.MemoryHistoryCandidate
	for _, proposal := range proposals {
		if proposal.Kind == store.MemFact {
			p = proposal
			break
		}
	}
	if p.ID == 0 || p.Approved || len(p.Sources) == 0 {
		t.Fatalf("candidate publication: %#v", p)
	}
	source, err := st.MemoryHistoryMessage(ctx, h, p.Sources[0])
	if err != nil || !strings.Contains(source.Text, "ПРОВЕРКА") {
		t.Fatalf("source: %#v %v", source, err)
	}
	if matches, _, err := st.MemoriesByFTS("ПРОВЕРКА", 10); err != nil || len(matches) != 0 {
		t.Fatalf("unapproved publication: %v %v", matches, err)
	}
	for i := 0; i < 2; i++ {
		if err = st.SetMemoryHistoryCandidate(ctx, h, p, true); err != nil {
			t.Fatal(err)
		}
	}
	matches, _, err := st.MemoriesByFTS("ПРОВЕРКА", 10)
	if err != nil || len(matches) != 1 || !matches[0].Confirmed || matches[0].Area != area || matches[0].SessionID != 0 {
		t.Fatalf("published fact: %v %v", matches, err)
	}
	expires, err := time.Parse(time.RFC3339, matches[0].Expires)
	if err != nil || time.Until(expires) < 89*24*time.Hour || time.Until(expires) > 91*24*time.Hour {
		t.Fatalf("published TTL: %s %v", matches[0].Expires, err)
	}
	snapshot := filepath.Join(t.TempDir(), "copy.db")
	if err := st.SnapshotTo(snapshot); err != nil {
		t.Fatal(err)
	}
	if err = store.RemoveMemoryHistoryFromSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	copied, err := store.OpenReadOnly(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := copied.MemoryHistorySessions(ctx, 10); err != nil || len(rows) != 0 {
		t.Fatalf("transcript in backup: %v %v", rows, err)
	}
	if rows, _, err := copied.MemoriesByFTS("ПРОВЕРКА", 10); err != nil || len(rows) != 1 {
		t.Fatalf("confirmed fact missing from backup: %v %v", rows, err)
	}
	if err = copied.Close(); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(snapshot); err != nil || strings.Contains(string(contents), "сохранить исходную ссылку") {
		t.Fatalf("removed raw history remains in backup pages: %v", err)
	}
	if ref, err := st.MemoryHistoryPublishedSource(ctx, matches[0].ID); err != nil || !strings.Contains(ref, ":source:") {
		t.Fatalf("published source: %q %v", ref, err)
	}
	scopeArea.Forget = true
	if err = st.SaveMemoryArea(scopeArea); err != nil {
		t.Fatal(err)
	}
	if matches, err := st.MemoryHistorySearch(ctx, h, "", 0, 10); err != nil || len(matches) != 0 {
		t.Fatalf("forgotten scope visible: %v %v", matches, err)
	}
	scopeArea.Forget = false
	if err = st.SaveMemoryArea(scopeArea); err != nil {
		t.Fatal(err)
	}
	if matches, err := st.MemoryHistorySearch(ctx, h, "", 0, 10); err != nil || len(matches) != 2 {
		t.Fatalf("history cleared on suspension: %v %v", matches, err)
	}
	push.Ticket = ticket()
	if err = st.DeleteMemoryHistory(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, req); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("deleted preflight: %v", err)
	}
	if _, err = call(ctx, push); !errors.Is(err, store.ErrMemoryHistoryAccess) {
		t.Fatalf("deleted import: %v", err)
	}
}

func TestMemoryHistoryLocalModelCitationsAndWindowProgress(t *testing.T) {
	e, st := newMemoryTestEngine(t, "", nil)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get(llm.LocalModelOnlyHeader) != "1" {
			t.Error("history called model without loopback-only transport")
			http.Error(w, "bad request", 400)
			return
		}
		var payload struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) == 0 {
			t.Errorf("decode model request: %v", err)
			http.Error(w, "bad request", 400)
			return
		}
		_, data, ok := strings.Cut(payload.Messages[len(payload.Messages)-1].Content, "Evidence (JSON):\n")
		var window []historyReviewInput
		if !ok || json.Unmarshal([]byte(data), &window) != nil || len(window) == 0 {
			t.Error("model request has no evidence")
			http.Error(w, "bad request", 400)
			return
		}
		source := window[len(window)-1]
		answer := fmt.Sprintf("{\"items\":[{\"kind\":\"fact\",\"text\":%q,\"evidence\":[{\"id\":%d,\"quote\":%q}]},{\"kind\":\"fact\",\"text\":\"Неподтверждённая запись\",\"evidence\":[{\"id\":%d,\"quote\":\"придуманная цитата\"}]}]}",
			"Подтверждён этап "+source.Content, source.ID, source.Content, source.ID)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
	}))
	defer server.Close()
	if err := e.AddModel(ModelConf{Name: "local-history", Type: "openai", BaseURL: server.URL + "/v1", Model: "fixture", Trusted: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRoleField(RoleMemory, "model", "local-history"); err != nil {
		t.Fatal(err)
	}
	const repo = "/fixture/project"
	if err := st.SaveAgent(&store.Agent{Name: "station", Fingerprint: "fp-test", State: store.AgentOK, Allowed: []string{CanMemory}}); err != nil {
		t.Fatal(err)
	}
	c, err := st.MemoryConsumer(store.ConsumerMCP, "Codex", repo)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetConsumerAreas(c.ID, []string{"код"}); err != nil {
		t.Fatal(err)
	}
	h := store.MemoryHistorySession{
		MemoryHistoryScope: store.MemoryHistoryScope{Device: "station", Fingerprint: "fp-test", Agent: "Codex", Path: repo, Area: "код", Consumer: c.ID},
		ExternalID:         "window-test", Updated: time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339Nano),
	}
	var messages []store.MemoryHistoryMessage
	for i := 1; i <= 13; i++ {
		messages = append(messages, store.MemoryHistoryMessage{ID: fmt.Sprint(i), Role: "assistant", Text: fmt.Sprintf("Проверка синтетического этапа %d", i)})
	}
	var disclosed atomic.Bool
	ctx := llm.WithCallObserver(context.Background(), func(call llm.Call) {
		if call.Prompt != "" || call.Answer != "" {
			disclosed.Store(true)
		}
	})
	if n, err := st.AddMemoryHistory(ctx, h, messages); err != nil || n != 13 {
		t.Fatalf("import %d %v", n, err)
	}
	for i := 0; i < 2; i++ {
		if n := e.reviewIdleHistory(ctx, time.Minute); n != 1 {
			t.Fatalf("queued window %d: %d", i, n)
		}
	}
	if e.reviewIdleHistory(ctx, time.Minute) != 0 || calls.Load() != 2 || disclosed.Load() {
		t.Fatalf("checkpoint or private usage: calls=%d disclosed=%v", calls.Load(), disclosed.Load())
	}
	list, err := st.MemoryHistorySessions(ctx, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("sessions: %v %v", list, err)
	}
	h, err = st.MemoryHistorySession(ctx, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.MemoryHistoryCandidates(ctx, h)
	if err != nil || len(p) != 2 || !strings.Contains(p[0].Text, "13") || !strings.Contains(p[1].Text, "12") {
		t.Fatalf("citations/sequence: %v %v", p, err)
	}
	if before, _, err := st.MemoriesByFTS("синтетического", 10); err != nil || len(before) != 0 {
		t.Fatalf("unapproved in memory: %v %v", before, err)
	}
	if err := st.SetMemoryHistoryCandidate(ctx, h, p[0], true); err != nil {
		t.Fatal(err)
	}
	after, _, err := st.MemoriesByFTS("синтетического", 10)
	if err != nil || len(after) != 1 || !after[0].Confirmed || after[0].Area != "код" || after[0].SessionID != 0 {
		t.Fatalf("approved result: %v %v", after, err)
	}
}
