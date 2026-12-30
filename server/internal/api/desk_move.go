package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strings"
	"time"
)

func (s *Server) cachedAppointment(id string) (calendar.Event, time.Time) {
	cache := &s.deskData.meetings
	var found calendar.Event
	var updated time.Time
	for name, c := range s.eng.DeskMailConfigs() {
		if c == nil || c.Auth != store.AuthEWS {
			continue
		}
		scope := deskMailboxKey(name, c)
		cache.mu.Lock()
		for k, r := range cache.entries {
			k.from, k.to = time.Time{}, time.Time{}
			if k != scope || !r.loaded.After(updated) {
				continue
			}
			for _, e := range r.items {
				if e.ID == id && e.Calendar == "ews:"+name {
					found, updated = e, r.loaded
					break
				}
			}
		}
		cache.mu.Unlock()
	}
	return found, updated
}

func meetingStamp(e calendar.Event) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%d\x00%d", e.Calendar, e.ID, e.Revision, e.RemoteVersion, e.Start.Unix(), e.End.Unix()))))
}
func meetingTheme(e calendar.Event) string {
	key := e.ID
	if strings.HasPrefix(e.Calendar, "ews:") {
		key = e.RemoteID
		if e.InviteUID != "" {
			key = e.InviteUID
		}
		if key == "" {
			key = e.ID
		}
	} else if e.RecurringID != "" {
		key = e.RecurringID
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(e.Calendar+"\x00"+key)))
}

const meetingThemesKey = "desk.calendar.themes"

func (s *Server) meetingThemes() map[string]string {
	themes := map[string]string{}
	if err := json.Unmarshal([]byte(s.eng.Store().Setting(meetingThemesKey, "{}")), &themes); err != nil || themes == nil {
		return map[string]string{}
	}
	return themes
}
func (s *Server) deskMoveKind(e calendar.Event) string {
	return moveKind(e, s.eng.MailboxReadOnly)
}
func moveKind(e calendar.Event, readOnly func(string) bool) string {
	if e.ReservationKey != "" || e.AllDay || e.Start.IsZero() || !e.Start.Before(e.End) || e.Start.Second() != 0 || e.End.Second() != 0 {
		return ""
	}
	if name, ok := strings.CutPrefix(e.Calendar, "ews:"); ok {
		if !e.ExchangeOrganizer || e.RemoteID == "" || e.RemoteVersion == "" || readOnly(name) {
			return ""
		}
		if e.RecurringID == "Occurrence" && e.InviteUID != "" {
			return "series"
		}
	} else if e.RecurringID != "" || len(e.Recurrence) > 0 || e.Calendar != "local" && !strings.HasPrefix(e.Calendar, "google:") {
		return ""
	}
	return "single"
}

func (s *Server) deskChangeMeeting(req actionRequest) (string, error) {
	if !req.desk && !browserCalendarAction(req) {
		return "", errUnhandled
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	var e calendar.Event
	if strings.HasPrefix(req.Target, "ews-") {
		e, _ = s.cachedAppointment(req.Target)
	} else {
		var err error
		e, err = s.eng.Store().CalendarEvent(req.Target)
		if err != nil {
			return "", err
		}
	}
	p := req.Params
	if e.ReservationKey != "" {
		return "", fmt.Errorf("техническая запись управляется исходной встречей")
	}
	if e.ID == "" || p["version"] != meetingStamp(e) {
		return "", fmt.Errorf("встреча изменилась. Обновите календарь")
	}
	if req.Action == "desk_calendar_delete" {
		return s.deleteDeskEvent(req, e)
	}
	if req.Action == "desk_calendar_color" {
		color := p["color"]
		if !s.hasMeetingColor(color) {
			return "", fmt.Errorf("выберите цвет темы")
		}
		themes := s.meetingThemes()
		if color == "" {
			delete(themes, meetingTheme(e))
		} else {
			themes[meetingTheme(e)] = color
		}
		data, err := json.Marshal(themes)
		if err != nil {
			return "", err
		}
		return "", s.eng.Store().SetSetting(meetingThemesKey, string(data))
	}
	kind := s.deskMoveKind(e)
	series := p["scope"] == "series"
	if req.Action != "desk_calendar_move" || p["confirmed"] != "true" || kind == "" || (series && kind != "series") || (!series && p["scope"] != "single") {
		return "", fmt.Errorf("перенос недоступен или не подтверждён")
	}
	const layout = "2006-01-02T15:04"
	start, er1 := time.ParseInLocation(layout, p["start"], time.Local)
	end, er2 := time.ParseInLocation(layout, p["end"], time.Local)
	day := func(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }
	if er1 != nil || er2 != nil || start.Format(layout) != p["start"] || end.Format(layout) != p["end"] || !end.After(start) || day(start) != day(end) || day(e.Start) != day(e.End) || series && day(start) != day(e.Start) {
		return "", fmt.Errorf("проверьте день и время встречи")
	}
	if start.Equal(e.Start) && end.Equal(e.End) {
		return "", nil
	}
	notify := p["notify"] == "true"
	if notify != (e.ExchangeMeeting || strings.HasPrefix(e.Calendar, "google:") && len(e.Attendees) > 0) {
		return "", fmt.Errorf("подтвердите уведомление участников")
	}
	next := e
	next.Start, next.End = start, end
	change, err := s.meetingChange(e, next, false, p)
	if err != nil {
		return "", err
	}
	if account, ok := strings.CutPrefix(e.Calendar, "ews:"); ok {
		conf := s.eng.DeskMailConfig(account)
		if conf == nil || conf.Auth != store.AuthEWS {
			return "", fmt.Errorf("Подключение изменилось. Обновите календарь")
		}
		scope := deskMailboxKey(account, conf)
		err := s.eng.MoveExchange(req.ctx, e, start, end, series, notify)
		if err != nil {
			s.deskData.meetings.expireAccount(account)
			return "", err
		}
		// Keep the accepted time visible while the next CalendarView obtains fresh change keys.
		moved := s.deskData.projectAcceptedMove(scope, e, start, end, series)
		if change == nil {
			change = &store.MeetingChange{Key: meetingKey(e)}
		}
		change.ExchangeIDs = moved
		if id := moved[e.ID]; id != "" {
			e.ID = id
		}
		e.Start, e.End = start, end
		return "", s.eng.Store().RecordExchangeChange(change, s.agendaSourceUpdate(e, false)...)
	}
	e.Start, e.End = start, end
	if strings.HasPrefix(e.Calendar, "google:") {
		col, err := s.googleCalendarCollection(e.Calendar)
		if err != nil {
			return "", err
		}
		if browserCalendarAction(req) && (!col.Writable || s.eng.MailboxReadOnly(col.Account)) {
			return "", fmt.Errorf("календарь доступен только для чтения")
		}
		provider, err := s.googleCalendar(col.Account)
		if err != nil {
			return "", err
		}
		e, err = provider.Write(req.ctx, col, e, notify)
		if err != nil {
			return "", err
		}
	}
	if err := s.eng.Store().SaveCalendarEventWithTasks(e, change, s.agendaSourceUpdate(e, false)...); err != nil {
		return "", err
	}
	if e.RemoteID == "" {
		s.saveCalendarReminder(e)
	}
	return "", nil
}

// Readers hold shallow snapshots. Replace backing arrays rather than modifying published items.
// A recurring master changes ordinary occurrences only, never individual exceptions.
func (s *deskSources) projectAcceptedMove(scope deskSourceKey, original calendar.Event, start, end time.Time, series bool) map[string]string {
	movedIDs := map[string]string{}
	updateID := func(event *calendar.Event) {
		if event.RemoteID == "" || event.Calendar != "ews:"+scope.name {
			return
		}
		nextID := engine.ExchangeEventID(scope.name, event.RemoteID, event.Start)
		if nextID != event.ID {
			movedIDs[event.ID] = nextID
			event.ID = nextID
		}
	}
	moved := original
	moved.Start, moved.End, moved.RemoteVersion = start, end, ""
	updateID(&moved)
	m := &s.meetings
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, r := range m.entries {
		from, to := k.from, k.to
		k.from, k.to = time.Time{}, time.Time{}
		if k != scope {
			continue
		}
		r.attempt = time.Time{}
		r.invalidated = r.loading
		next := make([]calendar.Event, 0, len(r.items)+1)
		matched := false
		for _, e := range r.items {
			if e.ID == original.ID {
				matched = true
				if meetingStamp(e) != meetingStamp(original) {
					next = append(next, e)
					continue
				}
				e.Start, e.End = start, end
			} else if series && original.InviteUID != "" && e.Calendar == original.Calendar && e.InviteUID == original.InviteUID && e.RecurringID == "Occurrence" {
				e.Start = e.Start.Add(start.Sub(original.Start))
				e.End = e.End.Add(end.Sub(original.End))
			} else {
				next = append(next, e)
				continue
			}
			e.RemoteVersion = ""
			updateID(&e)
			if overlapsMeeting(e, from, to) {
				next = append(next, e)
			}
		}
		if !matched && !overlapsMeeting(original, from, to) && overlapsMeeting(moved, from, to) {
			next = append(next, moved)
		}
		r.items = next
	}
	return movedIDs
}
