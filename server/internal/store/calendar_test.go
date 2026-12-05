package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func TestCalendarUpdateRevisionAndSyncCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "calendar.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	local := calendar.Event{ID: "local", Calendar: "local", Title: "Моя встреча", AllDay: true,
		StartDate: "2026-12-10", EndDate: "2026-12-11"}
	if err := st.SaveCalendarEvent(local); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveCalendarEvent(local); !errors.Is(err, ErrCalendarRevision) {
		t.Fatalf("повтор создания: %v", err)
	}
	remote := calendar.Event{Calendar: "google:id", RemoteID: "abc", Title: "Встреча Google", RemoteVersion: "v1",
		AllDay: true, StartDate: "2026-12-10", EndDate: "2026-12-11"}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := st.ApplyCalendarChanges(remote.Calendar, calendar.Changes{Events: []calendar.Event{remote}, Cursor: "first"}, true, at); err != nil {
		t.Fatal(err)
	}
	remote.Title, remote.RemoteVersion = "Перенос встречи", "v2"
	if err := st.ApplyCalendarChanges(remote.Calendar, calendar.Changes{Events: []calendar.Event{remote}, Cursor: "next"}, false, at); err != nil {
		t.Fatal(err)
	}
	list, err := st.CalendarEvents(at, at.AddDate(0, 1, 0))
	if err != nil || len(list) != 2 || list[0].Revision+list[1].Revision != 3 {
		t.Fatalf("календарь: %+v, %v", list, err)
	}
	cursor, last, err := st.CalendarCursor(remote.Calendar)
	if cursor != "next" || !last.Equal(at) || err != nil {
		t.Fatalf("курсор: %q, %v, %v", cursor, last, err)
	}
	if err := st.ApplyCalendarChanges(remote.Calendar, calendar.Changes{Cancelled: []string{remote.RemoteID}, Cursor: "third"}, false, at); err != nil {
		t.Fatal(err)
	}
	list, err = st.CalendarEvents(at, at.AddDate(0, 1, 0))
	if err != nil || len(list) != 1 || list[0].ID != local.ID {
		t.Fatalf("отмена события Google: %+v, %v", list, err)
	}
}
