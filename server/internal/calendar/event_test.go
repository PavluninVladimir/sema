package calendar

import (
	"testing"
	"time"
)

func TestCalendarAllDayAndUnknownZone(t *testing.T) {
	var event Event
	event.Zone = "Europe/Samara"
	if err := event.ValidateTime("2026-12-10", "15:00", "2026-12-10", "16:00"); err != nil ||
		event.Start.UTC().Format(time.RFC3339) != "2026-12-10T11:00:00Z" {
		t.Fatalf("пояс события: %+v, %v", event, err)
	}
	event.AllDay = true
	if err := event.ValidateTime("2026-12-10", "", "2026-12-10", ""); err != nil || event.EndDate != "2026-12-11" {
		t.Fatalf("событие на весь день: %+v, %v", event, err)
	}
	data := []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:sync-example\r\nSUMMARY:Новая\r\n  встреча\r\nDTSTART;TZID=Unknown/City:20261210T150000\r\nEND:VEVENT\r\nEND:VCALENDAR")
	event, err := Invitation(data, Event{Zone: "UTC"})
	if err != nil || !event.Start.IsZero() || event.Title != "Новая встреча" || event.InviteUID != "sync-example" {
		t.Fatalf("приглашение с неизвестным поясом: %+v, %v", event, err)
	}
}
