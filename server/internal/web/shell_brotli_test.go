package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestShellBrotli(t *testing.T) {
	h := Handler()
	for _, target := range []string{
		"/style.css", "/shell.css", "/app.js", "/htmx.js", "/desk_shell.js",
		"/content_parity.js", "/calendar_parity.js", "/agenda_parity.js", "/sw.js", "/workspace.js",
	} {
		t.Run(target, func(t *testing.T) {
			get := func(encoding string) *httptest.ResponseRecorder {
				res := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodGet, target, nil)
				request.Header.Set("Accept-Encoding", encoding)
				h.ServeHTTP(res, request)
				return res
			}
			raw, gz, br := get(""), get("gzip, br;q=0"), get("gzip, deflate, br, zstd")
			if gz.Header().Get("Content-Encoding") != "gzip" || br.Header().Get("Content-Encoding") != "br" {
				t.Fatalf("ожидались gzip и br, получили %q и %q", gz.Header().Get("Content-Encoding"), br.Header().Get("Content-Encoding"))
			}
			for _, res := range []*httptest.ResponseRecorder{raw, gz, br} {
				if res.Header().Get("Vary") != "Accept-Encoding" {
					t.Errorf("не разделены варианты сжатия")
				}
			}
			if br.Body.Len() >= gz.Body.Len() {
				t.Fatalf("br %d >= gzip %d", br.Body.Len(), gz.Body.Len())
			}
			if (target == "/shell.css" || target == "/app.js") && br.Body.Len() > 36*1024 {
				t.Errorf("ресурс первого экрана занимает %d байт после Brotli, бюджет 36 КиБ", br.Body.Len())
			}
			t.Logf("gzip %d, br %d", gz.Body.Len(), br.Body.Len())
			decoded, err := io.ReadAll(brotli.NewReader(br.Body))
			if err != nil || !bytes.Equal(decoded, raw.Body.Bytes()) {
				t.Fatalf("байты после распаковки изменились: %v", err)
			}
		})
	}
}
