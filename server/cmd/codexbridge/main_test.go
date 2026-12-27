package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/llm"
)

func TestCodexBridgeRejectsLocalOnlyRequests(t *testing.T) {
	handler := bridgeHandler("test-token")
	for header, want := range map[string]int{"1": http.StatusUnprocessableEntity, "": http.StatusBadRequest} {
		// Пустой промпт не запускает клиент. Защищённый запрос
		// отклоняется ещё до разбора этого тела.
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set(llm.LocalModelOnlyHeader, header)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("заголовок %q: HTTP %d, ожидали %d", header, w.Code, want)
		}
	}
}
