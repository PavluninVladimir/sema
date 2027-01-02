package engine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

// ExchangeEventID совпадает для проекции принятого переноса и следующего CalendarView.
// У разных вхождений серии может быть общий идентификатор элемента.
func ExchangeEventID(name, remoteID string, start time.Time) string {
	id := sha256.Sum256([]byte(name + "\x00" + remoteID + "\x00" + start.UTC().Format(time.RFC3339Nano)))
	return fmt.Sprintf("ews-%x", id[:16])
}

// ExchangeEvents использует то же подключение и запрет повторного входа,
// что и почта. Данные не проходят через обработку писем и не создают уведомлений о встречах.
func (e *Engine) ExchangeEvents(ctx context.Context, name string, from, to time.Time) ([]calendar.Event, error) {
	if _, err := e.mailClientAccount(name, false); err != nil {
		return nil, err
	}
	a, err := e.ewsUse("calendar", name)
	if err != nil {
		return nil, err
	}
	if a.Name != name || a.Auth != config.AuthEWS {
		return nil, fmt.Errorf("ящик Exchange недоступен")
	}
	c, err := ews.NewClient(ews.Config{URL: a.EWSURL, Login: a.Username, Password: a.IMAPPassword(), Auth: a.EWSAuth, CAFile: a.EWSCA,
		BeforeRequest: func() error { return RequireSource(e.store, "calendar", a.Name) },
	})
	if err != nil {
		return nil, err
	}
	rows, err := c.CalendarUpdates(ctx, from, to)
	e.ewsResult(a, err)
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Event, 0, len(rows))
	for _, r := range rows {
		id := ExchangeEventID(name, r.ID.ID, r.Start)
		ev := calendar.Event{ID: id, Calendar: "ews:" + name, Title: strings.TrimSpace(r.Subject), Place: r.Location, AllDay: r.AllDay}
		ev.RemoteID, ev.RemoteVersion = r.ID.ID, r.ID.ChangeKey
		ev.InviteUID = r.UID
		ev.ReservationKey = r.ReservationKey()
		ev.AgendaFree = r.FreeBusy == "Free" || r.Response == "Decline"
		ev.AgendaUnconfirmed = r.Meeting && r.Response != "Organizer" && r.Response != "Accept"

		ev.ExchangeOrganizer = r.Response == "Organizer"
		ev.ExchangeMeeting = r.Meeting
		if r.Meeting && !ev.ExchangeOrganizer {
			ev.InviteStatus = r.Response
			ev.InviteOrganizer = strings.TrimSpace(r.Organizer)
			if ev.InviteOrganizer == "" {
				ev.InviteOrganizer = r.OrganizerAddress
			}
		}
		if r.Cancelled {
			ev.InviteStatus = "Cancelled"
			ev.ExchangeOrganizer = false
		}
		if r.Kind == "Occurrence" || r.Kind == "Exception" {
			ev.RecurringID = r.Kind
		}
		if ev.Title == "" {
			ev.Title = "Без названия"
		}
		if ev.AllDay {
			ev.StartDate = r.Start.In(from.Location()).Format(time.DateOnly)
			ev.EndDate = r.End.In(from.Location()).Format(time.DateOnly)
			if ev.EndDate <= ev.StartDate {
				ev.EndDate = r.Start.In(from.Location()).AddDate(0, 0, 1).Format(time.DateOnly)
			}
		} else {
			ev.Start, ev.End = r.Start, r.End
			if ev.End.Equal(ev.Start) {
				ev.End = ev.Start.Add(time.Minute)
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

func (e *Engine) MoveExchange(ctx context.Context, event calendar.Event, start, end time.Time, series, notify bool) error {
	name, ok := strings.CutPrefix(event.Calendar, "ews:")
	if !ok || !event.ExchangeOrganizer || event.RemoteVersion == "" || event.RemoteID == "" || event.ExchangeMeeting != notify {
		return fmt.Errorf("эту встречу нельзя изменить")
	}
	if _, err := e.mailClientAccount(name, true); err != nil {
		return err
	}
	return e.deskExchange("calendar", name, func(_ context.Context, c *ews.Client) error {
		return c.Reschedule(ctx, ews.RescheduleRequest{ID: event.RemoteID, Version: event.RemoteVersion, UID: event.InviteUID, OldStart: event.Start, OldEnd: event.End, Start: start, End: end, Series: series, Notify: notify})
	})
}

// DeskMeetingBody читает только описание и перечень файлов одного открытого события.
func (e *Engine) DeskMeetingBody(event calendar.Event) (body ews.DeskBody, files []ews.DeskFile, err error) {
	name, ok := strings.CutPrefix(event.Calendar, "ews:")
	if !ok || event.RemoteID == "" {
		return body, nil, fmt.Errorf("встреча недоступна")
	}
	err = e.deskExchange("calendar", name, func(ctx context.Context, c *ews.Client) error {
		var fetchErr error
		body, files, fetchErr = c.DeskAppointment(ctx, event.RemoteID)
		return fetchErr
	})
	return
}

func (e *Engine) ReplyExchange(ctx context.Context, event calendar.Event, response string, series bool, proposedStart, proposedEnd time.Time) error {
	name, ok := strings.CutPrefix(event.Calendar, "ews:")
	if !ok || event.ExchangeOrganizer || !event.ExchangeMeeting {
		return fmt.Errorf("это не приглашение Exchange")
	}
	if _, err := e.mailClientAccount(name, true); err != nil {
		return err
	}
	return e.deskExchange("calendar", name, func(_ context.Context, c *ews.Client) error {
		return c.ReplyInvitation(ctx, ews.InvitationReply{ProposedStart: proposedStart, ProposedEnd: proposedEnd, ID: event.RemoteID, Version: event.RemoteVersion, UID: event.InviteUID, Previous: event.InviteStatus, Answer: response, Series: series, Start: event.Start, End: event.End})
	})
}

func (e *Engine) DeleteExchangeAppointment(ctx context.Context, event calendar.Event) error {
	name, ok := strings.CutPrefix(event.Calendar, "ews:")
	if !ok || name == "" || event.InviteStatus == "Cancelled" {
		return fmt.Errorf("удаление недоступно")
	}
	if _, err := e.mailClientAccount(name, true); err != nil {
		return err
	}
	kind := event.RecurringID
	if kind == "" {
		kind = "Single"
	}
	return e.deskExchange("calendar", name, func(_ context.Context, c *ews.Client) error {
		return c.DeleteAppointment(ctx, ews.DeleteAppointmentRequest{ID: event.RemoteID, Version: event.RemoteVersion, UID: event.InviteUID, Kind: kind, Response: event.InviteStatus,
			Start: event.Start, End: event.End, AllDay: event.AllDay, Meeting: event.ExchangeMeeting, Organizer: event.ExchangeOrganizer})
	})
}
