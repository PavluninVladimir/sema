package api

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type invitationDays struct {
	days   []Component
	events []calendar.Event
}

// Входящие приглашения не ограничены открытой неделей. Берём общий
// снимок Exchange, а для проверки пересечений — события тех же дней.
// Дни за границами вида не добавляются в сетку и обычное расписание.
func (s *Server) upcomingInvitationDays(now, from, to time.Time, accounts map[string]*store.MailConf, calendars map[string]bool) invitationDays {
	var result invitationDays
	start, end := meetingPeriod(now, now)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !from.After(today) && !to.Before(end) {
		return result
	}
	dates := map[time.Time]bool{}
	var events []calendar.Event
	for _, name := range slices.Sorted(maps.Keys(accounts)) {
		c := accounts[name]
		if c == nil || c.Auth != store.AuthEWS {
			continue
		}
		key := deskMailboxKey(name, c)
		key.from, key.to = start, end
		cached := s.deskData.meetings.get(key, nil)
		for _, e := range cached.items {
			if e.InviteStatus == "Cancelled" || !overlapsMeeting(e, today, end) {
				continue
			}
			events = append(events, e)
			if e.InviteStatus != "NoResponseReceived" || !invitationStatus(e) || overlapsMeeting(e, from, to) {
				continue
			}
			if c.ReadOnly() && s.eng.Store().Setting("desk.reply."+meetingStamp(e), "") != "" {
				continue
			}
			date := e.Start.In(now.Location())
			if e.AllDay {
				var err error
				date, err = time.ParseInLocation(time.DateOnly, e.StartDate, now.Location())
				if err != nil {
					continue
				}
			} else if !e.End.After(now) {
				continue
			}
			day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, now.Location())
			if day.Before(today) {
				day = today
			}
			dates[day] = true
		}
	}
	if len(dates) == 0 {
		return result
	}
	days := slices.SortedFunc(maps.Keys(dates), time.Time.Compare)
	if local, err := s.eng.Store().CalendarEvents(days[0], days[len(days)-1].AddDate(0, 0, 1)); err == nil {
		for _, e := range local {
			if _, ok := calendars[e.Calendar]; ok || e.Calendar == "local" {
				events = append(events, e)
			}
		}
	}
	slices.SortStableFunc(events, func(a, b calendar.Event) int { return a.Start.Compare(b.Start) })
	// Сопоставляем событие только с теми датами, на которые оно попадает.
	buckets := make([][]calendar.Event, len(days))
	for _, e := range events {
		date := e.Start.In(now.Location()).Format(time.DateOnly)
		if e.AllDay {
			date = e.StartDate
		}
		i, _ := slices.BinarySearchFunc(days, date, func(d time.Time, key string) int {
			return strings.Compare(d.Format(time.DateOnly), key)
		})
		first := i
		for ; i < len(days) && overlapsMeeting(e, days[i], days[i].AddDate(0, 0, 1)); i++ {
			buckets[i] = append(buckets[i], e)
		}
		if i > first {
			result.events = append(result.events, e)
		}
	}
	for i, day := range days {
		next := day.AddDate(0, 0, 1)
		busy := buckets[i]
		for _, d := range deskAgenda(day, next, busy).Children {
			d.Style = "invitation-day"
			result.days = append(result.days, d)
		}
	}
	return result
}
