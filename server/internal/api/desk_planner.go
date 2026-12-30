package api

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// All three views share one snapshot. Opening a side panel must never poll a provider.
func (s *Server) deskPlanner(nav *Component, part, chosen string, from, to, now time.Time, events []calendar.Event, calendars []calendar.Collection) {
	focus, err := time.ParseInLocation(time.DateOnly, chosen, from.Location())
	if err != nil {
		return
	}
	first := focus.AddDate(0, 0, 1-focus.Day())
	names := [...]string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь", "Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"}
	nav.Title = fmt.Sprintf("%s %d", names[first.Month()-1], first.Year())
	nav.ID = chosen
	nav.Meta = now.In(from.Location()).Format("15:04")
	weekView := part == "calendar:week" || part == "calendar:work" || part == "calendar:seven"
	if weekView {
		_, week := focus.ISOWeek()
		nav.Caption = fmt.Sprintf("неделя %d", week)
	}
	mini := calendarGrid(first, first.AddDate(0, 1, 0), now, nil, true)
	mini.Title = nav.Title
	mini.Actions = []Action{calendarLink(part+"~"+first.AddDate(0, -1, 0).Format(time.DateOnly), "Предыдущий месяц"), calendarLink(part+"~"+first.AddDate(0, 1, 0).Format(time.DateOnly), "Следующий месяц")}
	for i := range mini.Children {
		day := &mini.Children[i]
		if day.ID == "" {
			continue
		}
		day.Actions = []Action{calendarLink(part+"~"+day.ID, day.Title)}
		if day.ID == chosen {
			day.Level = "selected"
		} else if weekView && day.ID >= from.Format(time.DateOnly) && day.ID < to.Format(time.DateOnly) {
			day.Level = "period"
		}
	}
	sources := Component{Type: "section", Style: "calendar-sources", Title: "Мои календари", Children: []Component{{Type: "row", ID: "local", Title: localCalendarLabel}}}
	writable := make(map[string]bool, len(calendars))
	for _, col := range calendars {
		writable[col.Key()] = col.Writable
		sources.Children = append(sources.Children, Component{Type: "row", ID: col.Key(), Title: col.Title, Caption: col.Account})
	}
	accounts := s.eng.DeskMailConfigs()
	for name, conf := range accounts {
		if conf != nil && conf.Auth == store.AuthEWS {
			sources.Children = append(sources.Children, Component{Type: "row", ID: "ews:" + name, Title: name})
		}
	}
	slices.SortFunc(sources.Children[1:], func(a, b Component) int { return strings.Compare(a.ID, b.ID) })
	schedule := deskAgenda(from, to, events)
	extra := s.upcomingInvitationDays(now.In(from.Location()), from, to, accounts, writable)
	schedule.Children = append(schedule.Children, extra.days...)
	events = append(slices.Clip(events), extra.events...)
	index := make(map[string]calendar.Event, len(events))
	for _, event := range events {
		index["calendar:event~"+event.ID] = event
	}
	idx, _ := s.meetingIndex()
	readOnly := func(name string) bool { c := accounts[name]; return c == nil || c.ReadOnly() }
	for i := range schedule.Children {
		day := &schedule.Children[i]
		date, _ := time.ParseInLocation(time.DateOnly, day.ID, from.Location())
		day.Title = dayTitle(date)
		if date.Equal(focus) {
			day.Level = "selected"
		}
		if day.ID == now.In(from.Location()).Format(time.DateOnly) {
			day.Style = "today"
		}
		day.Actions = []Action{calendarLink("calendar:day~"+day.ID, day.Title)}
		for j := range day.Children {
			item := &day.Children[j]
			event := index[item.Actions[0].Target]
			item.Role = event.Calendar
			item.Caption = compactMeetingPlace(event.Place)
			item.ID = meetingStamp(event)
			if action, ok := deskDeleteAction(event, readOnly, writable[event.Calendar]); ok {
				action.Confirm += cancelNote(idx.links[meetingKey(event)])
				item.Menu = append(item.Menu, action)
			}
			s.invitationState(item, event, readOnly)
			item.Badge = idx.project(event).MeetingColor
			if event.ReservationKey == "" {
				item.Props = append(item.Props, Prop{Label: "Проект", Value: idx.project(event).Name})
				item.Fields = deadlineFields(idx.links[meetingKey(event)], 0)
			}
			if event.RecurringID != "" {
				item.Subtitle = "series"
			}
			if !event.AllDay && event.Start.In(from.Location()).Format(time.DateOnly) == day.ID && event.End.In(from.Location()).Format(time.DateOnly) == day.ID {
				item.Level = moveKind(event, readOnly)
				if event.ExchangeMeeting || strings.HasPrefix(event.Calendar, "google:") && len(event.Attendees) > 0 {
					item.Meta = "notify"
				}
			}
		}
	}
	slices.SortFunc(schedule.Children, func(a, b Component) int { return strings.Compare(a.ID, b.ID) })
	for _, color := range s.meetingPalette() {
		nav.Props = append(nav.Props, Prop{Label: color.key, Value: color.description})
	}
	// Keep cancellation notices in the account sidebar, outside the agenda.
	for i := range sources.Children {
		for _, notice := range nav.Children {
			if notice.Style == "cancelled" && notice.Role == sources.Children[i].ID {
				sources.Children[i].Children = append(sources.Children[i].Children, notice)
			}
		}
	}
	nav.Children = []Component{mini, sources, schedule}
}

func deskMailDay(date, now time.Time) string {
	if date.IsZero() {
		return ""
	}
	d := date.In(now.Location()).Format(time.DateOnly)
	switch d {
	case now.Format(time.DateOnly):
		return "Сегодня"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Вчера"
	}
	return ruDateShort(date.In(now.Location()))
}
