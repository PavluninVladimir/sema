package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPWACalendarGETTravelsCompressed(t *testing.T) {
	s, _ := testServer(t)
	s.calendarNow = func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local) }
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	if err != nil {
		t.Fatal(err)
	}
	const screen = "calendar:week~2026-12-17"
	const endpoint = "/api/pwa/calendar?screen=" + screen
	request := asBrowser(http.MethodGet, endpoint, "", owner)
	request.Header.Set("Accept-Encoding", "gzip, deflate")
	packed := serve(s, request)
	plain := serve(s, asBrowser(http.MethodGet, endpoint, "", owner))
	for _, response := range []*httptest.ResponseRecorder{plain, packed} {
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" ||
			response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Ответ календаря: %d, заголовки %v", response.Code, response.Header())
		}
	}
	if packed.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(packed.Header().Get("Vary"), "Accept-Encoding") ||
		plain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("Заголовки представлений: gzip %v, обычное %v", packed.Header(), plain.Header())
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	decoded, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, plain.Body.Bytes()) {
		t.Fatal("Распакованный и обычный ответы различаются")
	}
	var doc Document
	if err := json.Unmarshal(decoded, &doc); err != nil || doc.Screen != screen || len(doc.Components) == 0 {
		t.Fatalf("Неверный документ календаря: экран %q, ошибка %v", doc.Screen, err)
	}
	t.Logf("Ответ недели: %d байт gzip, %d байт JSON", packed.Body.Len(), plain.Body.Len())

	for _, tc := range []struct {
		name   string
		method string
		path   string
		token  string
		status int
	}{
		{"без сессии", http.MethodGet, endpoint, "", http.StatusUnauthorized},
		{"чужой экран", http.MethodGet, "/api/pwa/calendar?screen=inbox", owner, http.StatusNotFound},
		{"заголовки календаря", http.MethodHead, endpoint, owner, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := asBrowser(tc.method, tc.path, "", tc.token)
			r.Header.Set("Accept-Encoding", "gzip")
			out := serve(s, r)
			if out.Code != tc.status || out.Header().Get("Content-Encoding") != "" || out.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Ожидался ответ %d без сжатия, получены %d и %v", tc.status, out.Code, out.Header())
			}
		})
	}
}
