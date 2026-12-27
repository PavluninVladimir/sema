package calendar

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const googleReservationProperty = "semaReservation"

func (g *Google) ApplyReservation(ctx context.Context, col Collection, desired Event, previous ReservationState, remove bool, begin func(ReservationAttempt) error) (Event, error) {
	if !col.Writable {
		return Event{}, fmt.Errorf("календарь доступен только для чтения")
	}
	remoteID := strings.ReplaceAll(desired.ReservationKey, "-", "")
	desired.RemoteID = remoteID
	base := googlePath(col.ID)
	path := base + "/" + remoteID
	query := url.Values{"sendUpdates": {"none"}}
	check := func(item googleEvent) (Event, error) {
		if item.ID != remoteID || item.Etag == "" || item.ExtendedProperties == nil ||
			item.ExtendedProperties.Private[googleReservationProperty] != desired.ReservationKey ||
			item.Summary != ReservationTitle || item.Description != "" || item.Location != "" ||
			item.Transparency != "" && item.Transparency != "opaque" || item.Visibility != "private" ||
			item.Reminders == nil || item.Reminders.UseDefault || len(item.Reminders.Overrides) != 0 ||
			item.Attendees != nil && len(*item.Attendees) != 0 || item.RecurringEvent != "" || len(item.Recurrence) != 0 {
			return Event{}, ErrReservationChanged
		}
		e, err := item.event(col)
		e.ID = desired.ID
		return e, err
	}
	write := func(method, endpoint, version string, want Event) (Event, error) {
		if err := begin(ReservationAttempt{RemoteID: remoteID, Version: version, Start: want.Start, End: want.End}); err != nil {
			return Event{}, err
		}
		guests := []googleGuest{}
		body := googleEvent{Summary: ReservationTitle,
			ExtendedProperties: &googleExtendedProperties{Private: map[string]string{googleReservationProperty: desired.ReservationKey}},
			Transparency:       "opaque", Visibility: "private", Attendees: &guests,
			Reminders: &googleReminders{UseDefault: false},
			Start:     googleMoment{DateTime: want.Start.Format(time.RFC3339), TimeZone: "UTC"},
			End:       googleMoment{DateTime: want.End.Format(time.RFC3339), TimeZone: "UTC"},
		}
		if method == http.MethodPost {
			body.ID = remoteID
		}
		var saved googleEvent
		err := g.call(ctx, method, endpoint, query, version, body, &saved)
		if hasGoogleStatus(err, http.StatusPreconditionFailed) || hasGoogleStatus(err, http.StatusConflict) {
			return Event{}, ErrReservationChanged
		}
		if err != nil {
			return Event{}, err
		}
		result, err := check(saved)
		if err == nil && !sameGoogleReservationTime(want, result) {
			err = ErrReservationChanged
		}
		return result, err
	}

	var current googleEvent
	err := g.call(ctx, http.MethodGet, path, nil, "", nil, &current)
	missing := hasGoogleStatus(err, http.StatusNotFound) || hasGoogleStatus(err, http.StatusGone) || err == nil && current.Status == "cancelled"
	var found Event
	if missing {
		switch {
		case remove:
			return desired, nil
		case previous.Attempt.Remove:
			return Event{}, ErrReservationRemoved
		case previous.Version != "" || previous.Attempt.Version != "":
			return Event{}, ErrReservationChanged
		}
		creating := desired
		if !previous.Attempt.Start.IsZero() {
			// Повторяем создание с тем же ID и интервалом. После подтверждения
			// уже известную запись можно перенести к новой цели.
			creating.Start, creating.End = previous.Attempt.Start, previous.Attempt.End
		}
		found, err = write(http.MethodPost, base, "", creating)
		if err != nil {
			return Event{}, err
		}
	} else {
		if err != nil {
			return Event{}, err
		}
		found, err = check(current)
		if err != nil {
			return Event{}, err
		}
		if !previous.OwnsVersion(found.RemoteID, found.RemoteVersion, found.Start, found.End) {
			return Event{}, ErrReservationChanged
		}
	}
	if remove {
		if err := begin(ReservationAttempt{RemoteID: found.RemoteID, Version: found.RemoteVersion, Start: found.Start, End: found.End, Remove: true}); err != nil {
			return Event{}, err
		}
		return desired, g.Remove(ctx, col, found, false)
	}
	if sameGoogleReservationTime(desired, found) {
		return found, nil
	}
	return write(http.MethodPatch, path, found.RemoteVersion, desired)
}

func sameGoogleReservationTime(want, actual Event) bool {
	return actual.Start.Equal(want.Start.Truncate(time.Second)) && actual.End.Equal(want.End.Truncate(time.Second))
}
