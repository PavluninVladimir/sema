package calendar

import (
	"fmt"
	"strings"
	"time"
)

const ClockFormat = "15:04"

type Event struct {
	ReservationKey                        string `json:",omitempty"`
	AgendaFree, AgendaUnconfirmed         bool   `json:",omitempty"`
	AgendaUID, AgendaOccurrence           string `json:",omitempty"`
	InviteStatus, InviteOrganizer         string `json:",omitempty"`
	ExchangeOrganizer, ExchangeMeeting    bool   `json:",omitempty"`
	ID, Calendar, RemoteID, RemoteVersion string
	Title, Notes, Place, Zone             string
	Start, End                            time.Time
	StartDate, EndDate                    string
	AllDay                                bool
	InviteUID, RecurringID                string
	InviteSequence                        int
	ReminderMinutes                       *int
	Attendees, Recurrence                 []string
	Revision, SourceMessage               int64
}

// ValidateTime хранит даты событий на весь день отдельно от моментов UTC.
func (e *Event) ValidateTime(startDate, startClock, endDate, endClock string) error {
	if e.AllDay {
		start, err := time.Parse(time.DateOnly, startDate)
		if err != nil {
			return fmt.Errorf("укажите дату начала")
		}
		end, err := time.Parse(time.DateOnly, endDate)
		if err != nil || end.Before(start) {
			return fmt.Errorf("укажите последний день события, начиная с даты начала")
		}
		e.StartDate, e.EndDate = startDate, end.AddDate(0, 0, 1).Format(time.DateOnly)
		e.Start, e.End = time.Time{}, time.Time{}
		return nil
	}
	zone, err := time.LoadLocation(e.Zone)
	if err != nil || e.Zone == "" || e.Zone == "Local" {
		return fmt.Errorf("укажите часовой пояс, например Europe/Samara")
	}
	start, err := parseClockTime(startDate, startClock, zone)
	if err != nil {
		return fmt.Errorf("укажите корректное время начала в поясе %s", e.Zone)
	}
	end, err := parseClockTime(endDate, endClock, zone)
	if err != nil || !end.After(start) {
		return fmt.Errorf("время конца должно быть позже начала")
	}
	e.Start, e.End = start.UTC(), end.UTC()
	e.StartDate, e.EndDate = "", ""
	return nil
}

func parseClockTime(date, clock string, zone *time.Location) (time.Time, error) {
	want := strings.TrimSpace(date) + " " + strings.TrimSpace(clock)
	layout := time.DateOnly + " " + ClockFormat
	parsed, err := time.ParseInLocation(layout, want, zone)
	if err != nil {
		return time.Time{}, err
	}
	if parsed.Format(layout) != want {
		return time.Time{}, fmt.Errorf("время попало в пропуск при переходе часового пояса")
	}
	return parsed, nil
}
