package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"strings"
	"time"
)

func invitationStatus(e calendar.Event) bool {
	return e.ExchangeMeeting && !e.ExchangeOrganizer && e.RemoteVersion != "" && e.RemoteID != "" && (e.InviteStatus == "NoResponseReceived" || e.InviteStatus == "Accept" || e.InviteStatus == "Tentative")
}
func (s *Server) invitationState(row *Component, e calendar.Event, readOnly func(string) bool) {
	name, ok := strings.CutPrefix(e.Calendar, "ews:")
	if !ok || !invitationStatus(e) {
		return
	}
	row.Style = "invitation"
	row.Detail = e.InviteOrganizer
	row.Tint = e.InviteStatus
	if e.RecurringID == "Occurrence" && e.InviteUID != "" {
		row.Layout = "occurrence"
	}
	if readOnly(name) {
		row.Dot = "local"
		if answer := s.eng.Store().Setting("desk.reply."+meetingStamp(e), ""); answer != "" {
			row.Tint = answer
		}
	}
}
func (s *Server) replyInvitation(req actionRequest) (string, error) {
	if !req.desk && !browserCalendarAction(req) {
		return "", errUnhandled
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	e, _ := s.cachedAppointment(req.Target)
	p := req.Params
	answer := p["answer"]
	name, ok := strings.CutPrefix(e.Calendar, "ews:")
	series := p["scope"] == "series"
	if !ok || !invitationStatus(e) || p["version"] != meetingStamp(e) || (answer != "Accept" && answer != "Tentative" && answer != "Decline") || (series && (e.RecurringID != "Occurrence" || e.InviteUID == "")) || (!series && p["scope"] != "single") {
		return "", fmt.Errorf("приглашение изменилось. Обновите календарь")
	}
	var start, end time.Time
	proposing := p["start"] != "" || p["end"] != ""
	if proposing {
		const layout = "2006-01-02T15:04"
		var a, b error
		start, a = time.ParseInLocation(layout, p["start"], time.Local)
		end, b = time.ParseInLocation(layout, p["end"], time.Local)
		if a != nil || b != nil || start.Format(layout) != p["start"] || end.Format(layout) != p["end"] || start.Format(time.DateOnly) != end.Format(time.DateOnly) || !end.After(start) || !start.After(s.now()) || series || e.AllDay || answer == "Accept" || p["delivery"] != "send" {
			return "", fmt.Errorf("укажите новое время одной встречи в будущем")
		}
	}
	if s.eng.MailboxReadOnly(name) {
		if p["delivery"] != "local" || series {
			return "", fmt.Errorf("ящик только для чтения")
		}
		return req.Screen, s.eng.Store().SetSetting("desk.reply."+meetingStamp(e), answer)
	}
	if p["delivery"] != "send" || p["confirmed"] != "true" || !proposing && answer == e.InviteStatus {
		return "", fmt.Errorf("подтвердите отправку ответа")
	}
	err := s.eng.ReplyExchange(req.ctx, e, answer, series, start, end)
	if err != nil {
		s.deskData.meetings.expireAccount(name)
		return "", err
	}
	// Project the confirmed result while the background calendar refresh runs.
	m := &s.deskData.meetings
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, r := range m.entries {
		if key.name != name {
			continue
		}
		r.attempt = time.Time{}
		r.invalidated = r.loading
		items := make([]calendar.Event, 0, len(r.items))
		for _, old := range r.items {
			if meetingStamp(old) == meetingStamp(e) || series && old.Calendar == e.Calendar && old.InviteUID == e.InviteUID && old.RecurringID == "Occurrence" {
				if answer == "Decline" {
					continue
				}
				old.InviteStatus = answer
				old.RemoteVersion = ""
			}
			items = append(items, old)
		}
		r.items = items
	}
	return req.Screen, nil
}
