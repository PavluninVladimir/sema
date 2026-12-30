package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestDiagramAssetIntegrity(t *testing.T) {
	h := Handler()
	for _, module := range []string{"bpmn", "swagger", "excalidraw"} {
		for _, asset := range []string{"index.html", "editor.js", "editor.css"} {
			path := "/diagram-modules/" + module + "/" + asset
			want, err := files.ReadFile("static" + path)
			if err != nil || !IsShell(path) || len(want) == 0 {
				t.Fatalf("missing asset %s: %v", path, err)
			}
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Header.Set("Accept-Encoding", "br")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != 200 || rec.Header().Get("Content-Type") != contentType(asset) {
				t.Fatalf("%s: %d %v", path, rec.Code, rec.Header())
			}
			var data io.Reader = rec.Body
			if rec.Header().Get("Content-Encoding") == "br" {
				data = brotli.NewReader(data)
			}
			got, err := io.ReadAll(data)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("embedded %s changed in transit: %v", path, err)
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("CORS leaked onto %s", path)
			}
			if asset == "index.html" {
				r.Header.Set("If-None-Match", rec.Header().Get("ETag"))
				cached := httptest.NewRecorder()
				h.ServeHTTP(cached, r)
				if cached.Code != 304 || cached.Header().Get("Content-Security-Policy") != diagramPolicy || cached.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
					t.Fatalf("unsafe cache revalidation %s: %d %v", path, cached.Code, cached.Header())
				}
			}
		}
	}
}

func TestDiagramAssetBoundary(t *testing.T) {
	h := Handler()
	for _, p := range []string{"", "/", "/unknown/index.html", "/bpmn/", "/bpmn/more.html", "/bpmn/editor.js.map", "/bpmn/%69ndex.html", "/bpmn/../swagger/index.html", "/excalidraw/fonts/", "/excalidraw/fonts/missing.woff2"} {
		path := "/diagram-modules" + p
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 404 || strings.Contains(rec.Body.String(), "<html") || rec.Header().Get("X-Frame-Options") == "SAMEORIGIN" {
			t.Errorf("%s unexpectedly served: %d", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/diagram-modules/bpmn/index.html", nil))
	if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST accepted: %d", rec.Code)
	}
}
