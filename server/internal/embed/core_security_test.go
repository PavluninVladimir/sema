package embed

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCoreEmbeddingResponse(t *testing.T) {
	for _, data := range []string{
		`[{"index":1,"embedding":[1]},{"index":1,"embedding":[2]}]`,
		`[{"index":-1,"embedding":[1]},{"index":0,"embedding":[2]}]`,
		`[{"index":3,"embedding":[1]},{"index":0,"embedding":[2]}]`,
		`[{"index":0,"embedding":[1,2]},{"index":1,"embedding":[2]}]`,
		`[{"index":0,"embedding":[]},{"index":1,"embedding":[]}]`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"data":%s}`, data) }))
		_, err := New(srv.URL, "test", "").Embed(context.Background(), []string{"text", "other"})
		srv.Close()
		if err == nil {
			t.Fatalf("invalid response accepted: %s", data)
		}
	}
}
func TestCoreEmbeddingRedirect(t *testing.T) {
	var received atomic.Bool
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received.Store(true) }))
	defer dest.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "test", "").EmbedOne(context.Background(), "test"); err == nil || received.Load() {
		t.Fatal("followed redirect", err)
	}
}
