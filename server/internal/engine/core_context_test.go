package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestCoreModuleAccess(t *testing.T) {
	e, s := newTestEngine(t, "", nil)
	ctx := context.Background()
	now := time.Now()
	if err := s.IndexMeetings("test", now, now.Add(time.Hour), []calendar.Event{{ID: "event", Title: "Бюджет отдела", Start: now, End: now.Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.IndexLiveMail("test", []store.CoreItem{{Ref: "mail@test", Title: "Бюджет письмо", Body: "только почта"}}, time.Hour); err != nil {
		t.Fatal(err)
	}
	m := &Module{Name: "calendar-reader", Title: "События", Code: "function read(){return sema.calendar.events('Бюджет')}", Needs: []string{"calendar"}, Enabled: true}
	if err := e.InstallModule(m); err != nil {
		t.Fatal(err)
	}
	if err := e.EnableModule(m.Name, true); err != nil {
		t.Fatal(err)
	}
	res, err := e.RunModule(ctx, m.Name, "JSON.stringify(read())")
	if err != nil || res.Err != nil || !strings.Contains(res.Value, "отдела") || strings.Contains(res.Value, "почта") {
		t.Fatal(res, err)
	}
	res, err = e.RunModule(ctx, m.Name, "sema.mail.search('Бюджет')")
	if err == nil && res.Err == nil {
		t.Fatal("mail read without permission", res)
	}
	if err := e.EnableModule(m.Name, true); err != nil {
		t.Fatal(err)
	}
	var saved func([]any) (any, error)
	for _, tool := range e.toolsForFill(m.Needs, m.Name, "", nil) {
		if tool.Name == "calendar.events" {
			saved = tool.Fn
		}
	}
	if saved == nil {
		t.Fatal("calendar not available")
	}
	if rows, err := saved([]any{"Бюджет"}); err != nil || len(rows.([]map[string]string)) != 1 {
		t.Fatal(rows, err)
	}
	if err := e.EnableModule(m.Name, false); err != nil {
		t.Fatal(err)
	}
	if _, err := saved([]any{"Бюджет"}); err == nil {
		t.Fatal("cached read survived revocation")
	}
	for _, tool := range e.ToolsFor(nil) {
		switch tool.Name {
		case "mail.search", "files.search", "calendar.events", "wiki.search", "personal.search":
			t.Fatal(tool.Name)
		}
	}
}
func TestCoreLocalEmbedding(t *testing.T) {
	e, s := newTestEngine(t, "", nil)
	ctx := context.Background()
	if err := s.IndexLiveMail("test", []store.CoreItem{{Ref: "alpha@test", Title: "Договор", Body: "продление аренды"}}, time.Hour); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			fmt.Fprint(w, `{"data":[{"id":"bge-m3-mlx-fp16"},{"id":"chat"}]}`)
			return
		}
		requests.Add(1)
		var payload struct{ Input []string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		var data []map[string]any
		for i, s := range payload.Input {
			v := []float32{0, 1}
			if strings.Contains(s, "аренды") || s == "найм" {
				v = []float32{1, 0}
			}
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	if _, err := e.SetEmbeddings("bge-m3-mlx-fp16", srv.URL); err != nil {
		t.Fatal(err)
	}
	if list := e.askEmbedModels(srv.URL); len(list) != 1 || list[0] != "bge-m3-mlx-fp16" {
		t.Fatal(list)
	}
	if err := e.SetEmbedTrust(false); err != nil {
		t.Fatal(err)
	}
	if more, err := e.indexCoreBatch(ctx); more || err != nil || requests.Load() != 0 {
		t.Fatal(more, err)
	}
	if err := e.SetEmbedTrust(true); err != nil {
		t.Fatal(err)
	}
	if more, err := e.indexCoreBatch(ctx); err != nil || !more {
		t.Fatal(more, err)
	}
	f := store.CoreFilter{Sources: []string{"mail"}}
	got, err := e.coreLookup(ctx, f, "найм", 4)
	if err != nil || len(got) != 1 || got[0].Ref != "alpha@test" {
		t.Fatal(got, err)
	}
	if !strings.Contains(e.coreContext(ctx, "найм", []float32{1, 0}, nil, 0), "продление") {
		t.Fatal("context missing")
	}
	if e.coreContext(ctx, "найм", []float32{1, 0}, map[string]bool{"test": true}, 0) != "" {
		t.Fatal("closed account in context")
	}
	srv.Close()
	if got, err := e.coreLookup(ctx, f, "аренды", 4); err != nil || len(got) != 1 {
		t.Fatal("offline", got, err)
	}
	for _, url := range []string{"http://127.0.0.1@outside.test", "https://example.com", "http://localhost.example.com", "http://192.168.10.11:8080/v1"} {
		if coreLoopback(url) {
			t.Fatal(url)
		}
	}
}
