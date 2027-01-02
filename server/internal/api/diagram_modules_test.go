package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiagramModulePolicy(t *testing.T) {
	s, _ := testServer(t)
	h := s.Handler()
	get := func(path string) http.Header {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Origin", "null")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Header()
	}
	for _, mod := range []string{"bpmn", "swagger", "excalidraw"} {
		header := get("/diagram-modules/" + mod + "/index.html")
		if header.Get("X-Frame-Options") != "SAMEORIGIN" || header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %v", mod, header)
		}
		policy := header.Get("Content-Security-Policy")
		for name, value := range map[string]string{
			"sandbox": "allow-scripts", "frame-ancestors": "'self'", "default-src": "'none'", "connect-src": "'none'",
			"script-src": "'self'", "style-src": "'self' 'unsafe-inline'", "font-src": "'self' data:", "img-src": "data: blob:", "worker-src": "blob:",
			"object-src": "'none'", "frame-src": "'none'", "form-action": "'none'", "base-uri": "'none'",
		} {
			if directive(policy, name) != name+" "+value {
				t.Errorf("%s: unsafe %s: %s", mod, name, policy)
			}
		}
	}
	for _, path := range []string{"/", "/workspace.html", "/app.js", "/diagram-modules/swagger/editor.css", "/diagram-modules/bpmn/editor.js"} {
		header := get(path)
		if header.Get("X-Frame-Options") != "DENY" || directive(header.Get("Content-Security-Policy"), "frame-ancestors") != "frame-ancestors 'none'" || header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s changed policy: %v", path, header)
		}
	}
	font := get("/diagram-modules/excalidraw/fonts/Assistant/Assistant-Regular.woff2")
	if font.Get("Content-Type") != "font/woff2" || font.Get("Access-Control-Allow-Origin") != "*" || font.Get("Access-Control-Allow-Credentials") != "" || font.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("font: %v", font)
	}
}
