package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

func (e *Engine) ApplyExchangeReservation(ctx context.Context, desired calendar.Event, remove bool, authorize func() error) error {
	account, ok := strings.CutPrefix(desired.Calendar, "ews:")
	if !ok || account == "" {
		return fmt.Errorf("календарь Exchange недоступен")
	}
	if a, err := e.mailClientAccount(account, true); err != nil {
		return err
	} else if a.Auth != config.AuthEWS {
		return fmt.Errorf("календарь Exchange недоступен")
	}
	p, err := e.store.AgendaPlacement(desired.Calendar, desired.ReservationKey)
	if err != nil {
		return err
	}
	return e.deskExchange("calendar", account, func(_ context.Context, c *ews.Client) error {
		want := ews.CalendarReservation{Key: desired.ReservationKey, Start: desired.Start, End: desired.End}
		found, err := c.ApplyCalendarReservation(ctx, want, p.ReservationState, remove, func(attempt calendar.ReservationAttempt) error {
			if err := authorize(); err != nil {
				return err
			}
			return e.store.RecordAgendaAttempt(desired.Calendar, desired.ReservationKey, attempt, attempt.RemoteID == "")
		})
		if err != nil || remove {
			return err
		}
		return e.store.RememberAgendaPlacement(desired.Calendar, desired.ReservationKey, found.ID, found.Version)
	})
}
