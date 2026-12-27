package calendar

import (
	"encoding/base32"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const ReservationTitle = "Занято"

var ErrReservationChanged = errors.New("техническая запись изменилась в календаре")

var ErrReservationRemoved = errors.New("предыдущий резерв снят, для новой записи нужен новый ключ")
var ErrReservationPending = errors.New("календарь ещё не подтвердил создание технической записи")

// ReservationAttempt сохраняет отправляемое изменение и версию записи перед ним.
type ReservationAttempt struct {
	RemoteID, Version string
	Start, End        time.Time
	Remove            bool
}

type ReservationState struct {
	RemoteID, Version string
	Attempt           ReservationAttempt
}

func (s ReservationState) OwnsVersion(id, version string, start, end time.Time) bool {
	if version == "" || s.RemoteID != "" && s.RemoteID != id {
		return false
	}
	a := s.Attempt
	if a.RemoteID != "" && a.RemoteID != id {
		return false
	}
	return version == s.Version || version == a.Version ||
		!a.Remove && !a.Start.IsZero() && a.Start.Equal(start) && a.End.Equal(end)
}

func ReservationEvent(key, target string, start, end time.Time) Event {
	id := uuid.MustParse(key)
	return Event{
		ID: strings.TrimRight(base32.StdEncoding.EncodeToString(id[:]), "="), Calendar: target,
		ReservationKey: key, Title: ReservationTitle, Zone: "UTC", Start: start.UTC(), End: end.UTC(),
	}
}

func (e Event) ReservationTimes() (start, end time.Time, confirmed bool) {
	if e.ReservationKey != "" || e.InviteStatus == "Cancelled" || e.AgendaFree || e.AgendaUnconfirmed {
		return time.Time{}, time.Time{}, false
	}
	start, end = e.Start, e.End
	if e.AllDay {
		if e.Zone == "" || e.Zone == "Local" {
			return time.Time{}, time.Time{}, false
		}
		loc, err := time.LoadLocation(e.Zone)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		start, err = time.ParseInLocation(time.DateOnly, e.StartDate, loc)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		end, err = time.ParseInLocation(time.DateOnly, e.EndDate, loc)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
	}
	return start.UTC(), end.UTC(), !start.IsZero() && end.After(start)
}

func (e Event) ReservationIdentity() string {
	if e.RemoteID != "" {
		return e.RemoteID
	}
	return e.ID
}

// ReservationInvitation возвращает пару из UID и исходного начала
// повторения. Метки с неизвестным началом пригодны только для просмотра.
func (e Event) ReservationInvitation() (uid, occurrence string) {
	if e.AgendaUID != "" {
		if (e.RecurringID != "" || len(e.Recurrence) > 0) && e.AgendaOccurrence == "" {
			return "", ""
		}
		return e.AgendaUID, e.AgendaOccurrence
	}
	uid, recurrence, instance := strings.Cut(e.InviteUID, "\x1f")
	if instance {
		if t, err := time.Parse("20060102T150405Z", recurrence); err == nil {
			return uid, t.UTC().Format(time.RFC3339)
		}
		if t, err := time.Parse("20060102", recurrence); err == nil {
			return uid, t.Format(time.DateOnly)
		}
		return "", ""
	}
	if e.RecurringID != "" || len(e.Recurrence) > 0 {
		return "", ""
	}
	return uid, ""
}
