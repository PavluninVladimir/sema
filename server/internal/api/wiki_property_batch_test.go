package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWikiPropertyBatchOwnerPreviewApplyUndo(t *testing.T) {
	s, st := testServer(t)
	if e := st.SaveWikiPage(store.WikiPage{ID: "first", Title: "А", Body: "---\nОплата: да\n---\nprivate_body"}); e != nil {
		t.Fatal(e)
	}
	handler := s.Handler()
	owner, err := s.auth.OpenSession(1, "тест", "127.0.0.1", "wiki")
	if err != nil {
		t.Fatal(err)
	}
	input := store.WikiTypeRequest{Action: "preview", Key: "Оплата", Kind: "checkbox"}
	post := func(site string, authorized, hx bool, want int) store.WikiTypeResult {
		t.Helper()
		b, _ := json.Marshal(input)
		req := httptest.NewRequest("POST", "http://127.0.0.1:8765/api/pwa/wiki/property-type", bytes.NewReader(b))
		req.RemoteAddr = "203.0.113.1:9040"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", site)
		if authorized {
			req.AddCookie(&http.Cookie{Name: "sema_session", Value: owner})
		}
		if hx {
			req.Header.Set("HX-Request", "true")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want || strings.Contains(w.Body.String(), "private_body") {
			t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
		}
		var result store.WikiTypeResult
		if want == 200 && (w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil) {
			t.Fatal(w.Header(), w.Body.String())
		}
		return result
	}
	post("cross-site", true, true, 403)
	post("same-origin", true, false, 403)
	post("same-origin", false, true, 401)
	preview := post("same-origin", true, true, 200)
	if preview.Changed != 1 || preview.Rows[0].After != "true" || preview.Token == "" {
		t.Fatal(preview)
	}
	input.Action = "apply"
	input.Token = preview.Token
	post("same-origin", true, true, 400)
	input.Confirm = true
	applied := post("same-origin", true, true, 200)
	post("same-origin", true, true, 409)
	input.Action = "undo"
	input.Token = applied.Undo
	post("same-origin", true, true, 200)
	post("same-origin", true, true, 409)
}
