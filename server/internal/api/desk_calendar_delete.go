package api

import (
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func deskDeleteAction(e calendar.Event, readOnly func(string) bool, writable bool) (Action, bool) {
	if e.ID == "" || e.ReservationKey != "" || len(e.Recurrence) > 0 {
		return Action{}, false
	}
	mode := "personal"
	switch {
	case strings.HasPrefix(e.Calendar, "ews:"):
		if readOnly(strings.TrimPrefix(e.Calendar, "ews:")) || e.RemoteID == "" || e.RemoteVersion == "" || e.InviteStatus == "Cancelled" {
			return Action{}, false
		}
		if e.ExchangeMeeting {
			if e.ExchangeOrganizer {
				mode = "cancel"
			} else if invitationStatus(e) || e.InviteStatus == "Decline" {
				mode = "guest"
			} else {
				return Action{}, false
			}
		}
	case strings.HasPrefix(e.Calendar, "google:"):
		if !writable || e.Revision <= 0 || e.RemoteID == "" || e.RemoteVersion == "" {
			return Action{}, false
		}
		if len(e.Attendees) > 0 {
			mode = "cancel"
		}
	case e.Calendar == "local" && e.RemoteID == "" && e.Revision > 0:
	default:
		return Action{}, false
	}
	title := strings.Join(strings.Fields(e.Title), " ")
	if r := []rune(title); len(r) > 90 {
		title = string(r[:89]) + "…"
	}
	what := fmt.Sprintf("«%s»", title)
	if e.RecurringID != "" {
		what = fmt.Sprintf("только повторение «%s» за %s", title, eventDay(e).Format("02.01.2006"))
	}
	a := Action{Action: "desk_calendar_delete", Target: e.ID, Style: "destructive", Label: "Удалить событие…", Confirm: "Удалить " + what + " из календаря?", ConfirmOK: "Удалить", Value: mode}
	if e.RecurringID != "" {
		a.Label = "Удалить повторение…"
	}
	switch mode {
	case "cancel":
		a.Confirm = "Удалить " + what + " и отправить отмену всем участникам?"
		a.ConfirmOK = "Удалить и уведомить"
	case "guest":
		a.Confirm = "Удалить " + what + " только из вашего календаря? Организатор и участники не получат уведомлений."
		a.ConfirmOK = "Удалить у меня"
	}
	return a, true
}

// Вызывается под calendarMu после сверки версии показанного события.
func (s *Server) deleteDeskEvent(req actionRequest, e calendar.Event) (string, error) {
	var writable bool
	if strings.HasPrefix(e.Calendar, "google:") {
		col, err := s.googleCalendarCollection(e.Calendar)
		if err != nil {
			return "", err
		}
		writable = col.Writable
	}
	a, ok := deskDeleteAction(e, s.eng.MailboxReadOnly, writable)
	if !ok || req.Params["confirmed"] != "true" || req.Params["scope"] != "single" || req.Params["mode"] != a.Value {
		return "", fmt.Errorf("удаление недоступно или не подтверждено")
	}
	name, exchange := strings.CutPrefix(e.Calendar, "ews:")
	if !exchange {
		return req.Screen, s.deleteCalendarEvent(req, e)
	}
	change, err := s.meetingChange(e, e, true, nil)
	if err != nil {
		return "", err
	}
	if err := s.eng.DeleteExchangeAppointment(req.ctx, e); err != nil {
		s.deskData.meetings.expireAccount(name)
		return "", err
	}
	cache := &s.deskData.meetings
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for key, r := range cache.entries {
		if key.name != name {
			continue
		}
		r.attempt = time.Time{}
		r.invalidated = r.loading
		kept := make([]calendar.Event, 0, len(r.items))
		for _, item := range r.items {
			if item.ID != e.ID {
				kept = append(kept, item)
			}
		}
		r.items = kept
	}
	return req.Screen, s.eng.Store().RecordExchangeChange(change, s.agendaSourceUpdate(e, true)...)
}
