package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGooglePullPagesAndExpiredCursor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer local-fixture" || q.Get("singleEvents") != "true" || q.Get("showDeleted") != "true" {
			t.Errorf("запрос: %s", r.URL)
		}
		switch {
		case q.Get("syncToken") != "":
			if q.Get("timeMin") != "" || q.Get("timeMax") != "" {
				t.Error("инкрементальная загрузка получила несовместимые фильтры")
			}
			w.WriteHeader(http.StatusGone)
		case q.Get("pageToken") != "":
			fmt.Fprint(w, `{"items":[{"id":"cancelled","status":"cancelled"}],"nextSyncToken":"next"}`)
		default:
			fmt.Fprint(w, `{"items":[{"id":"first","summary":"Встреча","etag":"v1","start":{"dateTime":"2026-12-10T12:00:00+04:00"},"end":{"dateTime":"2026-12-10T13:00:00+04:00"}}],"nextPageToken":"two"}`)
		}
	}))
	defer server.Close()
	g := &Google{base: server.URL, http: server.Client(), token: func(_ context.Context) (string, error) {
		return "local-fixture", nil
	}}
	col := Collection{ID: "test@example.test", Zone: "Europe/Samara"}
	result, err := g.Pull(t.Context(), col, "", time.Now())
	if err != nil || len(result.Events) != 1 || result.Events[0].Start.UTC().Hour() != 8 ||
		len(result.Cancelled) != 1 || result.Cursor != "next" {
		t.Fatalf("результат: %+v, %v", result, err)
	}
	if _, err := g.Pull(t.Context(), col, result.Cursor, time.Now()); !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("протухший курсор: %v", err)
	}
}

func TestGoogleWriteGuardsAndReconciles(t *testing.T) {
	var posts int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			posts++
			var payload googleEvent
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if payload.ID == "" || r.URL.Query().Get("sendUpdates") != "none" {
				t.Errorf("создание: %+v %s", payload, r.URL)
			}
			w.WriteHeader(http.StatusConflict)
		case http.MethodGet:
			segments := strings.Split(r.URL.Path, "/")
			_ = json.NewEncoder(w).Encode(googleEvent{ID: segments[len(segments)-1], Etag: "saved",
				Summary: "Событие", Start: googleMoment{Date: "2026-12-10"}, End: googleMoment{Date: "2026-12-11"}})
		case http.MethodPatch:
			if r.Header.Get("If-Match") != "saved" {
				t.Error("обновление без проверки версии")
			}
			w.WriteHeader(http.StatusPreconditionFailed)
		default:
			t.Errorf("неожиданный запрос: %s", r.Method)
		}
	}))
	defer s.Close()
	g := &Google{base: s.URL, http: s.Client(), token: func(context.Context) (string, error) {
		return "local-fixture", nil
	}}
	col := Collection{ID: "work"}
	e := Event{ID: "stable-local-id", Title: "Событие", AllDay: true,
		StartDate: "2026-12-10", EndDate: "2026-12-11"}
	if _, err := g.Write(t.Context(), col, e, false); err == nil || posts != 0 {
		t.Fatalf("календари для чтения получили запись: %d, %v", posts, err)
	}
	col.Writable = true
	result, err := g.Write(t.Context(), col, e, false)
	if err != nil || result.RemoteID == "" || result.Revision != e.Revision || posts != 1 {
		t.Fatalf("результат сверки: %+v, %v", result, err)
	}
	if _, err := g.Write(t.Context(), col, result, false); !errors.Is(err, ErrRemoteChanged) {
		t.Fatalf("конфликт версии: %v", err)
	}
}
