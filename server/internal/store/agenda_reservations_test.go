package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func TestAgendaReservationTracksOnlyConfirmedSourceChanges(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	from := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	target := "google:fixture:writing"
	event := calendar.Event{ID: "original", Calendar: "local", Title: "Личная встреча", Notes: "Заметка",
		Place: "Место", Attendees: []string{"fixture@example.org"}, Start: from, End: from.Add(time.Hour)}
	update := func(e calendar.Event, remove bool) AgendaSourceUpdate {
		return AgendaSourceUpdate{Event: e, Targets: []string{"local", target, target}, Remove: remove}
	}
	read := func() AgendaWork {
		t.Helper()
		rows, err := st.PendingAgendaWork()
		if err != nil || len(rows) != 1 {
			t.Fatalf("ожидалась одна операция: %v, %v", rows, err)
		}
		return rows[0]
	}
	past := event
	past.ID, past.Start, past.End = "past", from.Add(-3*time.Hour), from.Add(-2*time.Hour)
	if err := st.SaveCalendarEvent(past, update(past, false)); err != nil {
		t.Fatal(err)
	}
	if pending, err := st.AgendaPendingCount(); err != nil || pending != 0 {
		t.Fatal(pending, err)
	}
	if err := st.SaveCalendarEvent(event, update(event, false)); err != nil {
		t.Fatal(err)
	}
	w := read()
	if w.Generation != 1 || w.Remove || w.Target != target || w.Key == "" || !w.Start.Equal(from) {
		t.Fatal(w)
	}
	moved := event
	moved.Start, moved.End = event.Start.Add(2*time.Hour), event.End.Add(2*time.Hour)
	if err := st.SaveCalendarEvent(moved, update(moved, false)); !errors.Is(err, ErrCalendarRevision) {
		t.Fatal(err)
	}
	if got := read(); got != w {
		t.Fatalf("непринятая правка попала в очередь: %v", got)
	}
	moved.Revision = 1
	if err := st.SaveCalendarEvent(moved, update(moved, false)); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgendaWork(w); err != nil {
		t.Fatal(err)
	}
	second := read()
	if second.Key != w.Key || second.Generation != 2 || !second.Start.Equal(moved.Start) {
		t.Fatal(second)
	}
	block := calendar.ReservationEvent(w.Key, target, second.Start, second.End)
	if err := st.RecordAgendaUpdates(AgendaSourceUpdate{Event: block, Targets: []string{"local"}}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != second {
		t.Fatalf("техническая запись попала в очередь: %v", got)
	}
	if err := st.DeleteCalendarEvent(moved.ID, 2, update(moved, true)); err != nil {
		t.Fatal(err)
	}
	cancelled := read()
	if cancelled.Key != w.Key || !cancelled.Remove || cancelled.Generation != 3 {
		t.Fatal(cancelled)
	}
	if err := st.FinishAgendaWork(cancelled); err != nil {
		t.Fatal(err)
	}
	if pending, err := st.AgendaPendingCount(); err != nil || pending != 0 {
		t.Fatal(pending, err)
	}
}

func TestAgendaLocalPlacementGuardsManualEvent(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	block := calendar.ReservationEvent("18d47bd9-e65b-4b04-bae9-30e40ca885d5", "local", now, now.Add(time.Hour))
	for range 2 {
		if err := st.CacheAgendaEvent(block, false); err != nil {
			t.Fatal(err)
		}
	}
	before, err := st.CalendarEvent(block.ID)
	if err != nil || before.Revision != 1 || before.Title != calendar.ReservationTitle {
		t.Fatalf("%+v %v", before, err)
	}
	for range 2 {
		if err := st.CacheAgendaEvent(block, true); err != nil {
			t.Fatal(err)
		}
	}
	manual := block
	manual.ReservationKey, manual.Title = "", "Обычное событие"
	if err := st.SaveCalendarEvent(manual); err != nil {
		t.Fatal(err)
	}
	for _, remove := range []bool{false, true} {
		if err := st.CacheAgendaEvent(block, remove); !errors.Is(err, calendar.ErrReservationChanged) {
			t.Fatalf("обычное событие затронуто: %v", err)
		}
	}
	if found, err := st.CalendarEvent(manual.ID); err != nil || found.Title != manual.Title {
		t.Fatalf("%+v %v", found, err)
	}
}

func TestAgendaReservationAttemptPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	target, key := "ews:fixture", "18d47bd9-e65b-4b04-bae9-30e40ca885d5"
	attempt := calendar.ReservationAttempt{Start: from, End: from.Add(time.Hour)}
	if err := st.RecordAgendaAttempt(target, key, attempt, true); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	found, err := st.AgendaPlacement(target, key)
	if err != nil || !found.Exists || found.Attempt != attempt || found.Version != "" {
		t.Fatalf("потеряна попытка создания: %+v, %v", found, err)
	}
	if err := st.RecordAgendaAttempt(target, key, attempt, true); !errors.Is(err, calendar.ErrReservationPending) {
		t.Fatalf("разрешено повторное создание: %v", err)
	}
	last := calendar.ReservationAttempt{RemoteID: "fixture-remote", Version: "v1", Start: from.Add(time.Hour), End: from.Add(2 * time.Hour)}
	if err := st.RecordAgendaAttempt(target, key, last, false); err != nil {
		t.Fatal(err)
	}
	found, err = st.AgendaPlacement(target, key)
	if err != nil || found.Attempt != last || !found.OwnsVersion("fixture-remote", "v2", last.Start, last.End) ||
		found.OwnsVersion("fixture-remote", "manual", from.Add(30*time.Minute), from.Add(90*time.Minute)) {
		t.Fatalf("последняя попытка не сверяется: %+v, %v", found, err)
	}
	if err := st.RememberAgendaPlacement(target, key, "fixture-remote", "v2"); err != nil {
		t.Fatal(err)
	}
	found, err = st.AgendaPlacement(target, key)
	if err != nil || !found.Exists || found.RemoteID != "fixture-remote" || found.Version != "v2" || found.Attempt != (calendar.ReservationAttempt{}) {
		t.Fatalf("подтверждённая версия не заменила попытку: %+v, %v", found, err)
	}
}
