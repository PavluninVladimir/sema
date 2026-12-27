package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type reservationTransport func(*http.Request) (*http.Response, error)

func (f reservationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGoogleReservationReconcilesAndKeepsManualEvents(t *testing.T) {
	var saved googleEvent
	var posts, patches, deletes int
	lost := errors.New("потерян ответ")
	col := Collection{ID: "work", Writable: true}
	from := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	block := ReservationEvent("18d47bd9-e65b-4b04-bae9-30e40ca885d5", col.Key(), from, from.Add(time.Hour))
	g := NewGoogle(func(context.Context) (string, error) { return "fixture", nil })
	g.http.Transport = reservationTransport(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		switch r.Method {
		case http.MethodGet:
			if saved.ID == "" {
				status = http.StatusNotFound
			}
		case http.MethodPost, http.MethodPatch:
			var body googleEvent
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if r.URL.Query().Get("sendUpdates") != "none" || body.Summary != ReservationTitle ||
				body.Description != "" || body.Location != "" || body.Attendees == nil || len(*body.Attendees) != 0 ||
				body.Reminders == nil || body.Reminders.UseDefault || len(body.Reminders.Overrides) != 0 ||
				body.Visibility != "private" || body.Transparency != "opaque" || len(body.Recurrence) != 0 {
				t.Fatalf("запрос раскрыл лишние поля: %+v", body)
			}
			if r.Method == http.MethodPost {
				posts++
				body.Etag = "v1"
			} else {
				patches++
				if r.Header.Get("If-Match") != saved.Etag {
					t.Fatal("перенос без проверки версии")
				}
				body.ID, body.Etag = saved.ID, fmt.Sprintf("v%d", patches+1)
			}
			saved = body
			return nil, lost
		case http.MethodDelete:
			deletes++
			if r.Header.Get("If-Match") != saved.Etag || r.URL.Query().Get("sendUpdates") != "none" {
				t.Fatal("удаление без проверки версии или с уведомлением")
			}
			saved = googleEvent{}
			return nil, lost
		}
		raw, _ := json.Marshal(saved)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	state := ReservationState{}
	apply := func(remove bool) (Event, error) {
		return g.ApplyReservation(t.Context(), col, block, state, remove, func(attempt ReservationAttempt) error {
			state.Attempt = attempt
			return nil
		})
	}
	if _, err := apply(false); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	// Вторая правка приходит до сверки создания.
	block.Start, block.End = block.Start.Add(time.Hour), block.End.Add(time.Hour)
	if _, err := apply(false); !errors.Is(err, lost) || posts != 1 || patches != 1 {
		t.Fatal(posts, patches, err)
	}
	// Провайдер принял и перенос, но подтверждение ещё не пришло.
	block.Start, block.End = block.Start.Add(time.Hour), block.End.Add(time.Hour)
	if _, err := apply(false); !errors.Is(err, lost) || patches != 2 {
		t.Fatal(patches, err)
	}
	saved.Description = "Ручное изменение"
	saved.Etag = "manual"
	if _, err := apply(true); !errors.Is(err, ErrReservationChanged) || deletes != 0 {
		t.Fatal(deletes, err)
	}
	saved.Description = ""
	saved.Etag = "v3"
	got, err := apply(false)
	if err != nil || posts != 1 || patches != 2 || got.RemoteVersion != "v3" ||
		got.ReservationKey != block.ReservationKey || !got.Start.Equal(block.Start) {
		t.Fatal(posts, patches, got, err)
	}
	state = ReservationState{RemoteID: got.RemoteID, Version: got.RemoteVersion}
	if _, err := apply(true); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if _, err := apply(true); err != nil || deletes != 1 {
		t.Fatal(deletes, err)
	}
	if _, err := apply(false); !errors.Is(err, ErrReservationRemoved) || posts != 1 {
		t.Fatal(posts, err)
	}
}
