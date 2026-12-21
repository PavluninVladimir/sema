package api

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// CalendarView expands recurrence and accepts up to one year. Anchor the
// default snapshot to the clock, never to the selected day or week.
func meetingPeriod(now, date time.Time) (time.Time, time.Time) {
	now = now.In(time.Local)
	month := ((int(now.Month()) + 5) % 12) + 1
	year := date.In(time.Local).Year()
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.Local)
	if date.Before(start) {
		start = start.AddDate(-1, 0, 0)
	}
	return start, start.AddDate(1, 0, 0)
}

func (s *Server) meetingData(scope deskSourceKey, start, end time.Time) deskResult[calendar.Event] {
	key := scope
	key.from, key.to = start, end
	cache := &s.deskData.meetings
	identity := fmt.Sprintf("%q/%q/%q/%d/%x/%s", key.login, key.host, key.url, key.port, key.connection, start.Location())
	// Only read SQLite on a cold miss. Don't hold the cache lock for disk I/O.
	if previous := cache.get(key, nil); previous.loaded.IsZero() && !previous.loading && previous.problem == "" {
		if events, loaded := s.eng.Store().MeetingSnapshot(key.name, identity, start, end); !loaded.IsZero() {
			cache.mu.Lock()
			if cache.entries[key] == nil && len(cache.entries) < 32 {
				cache.entries[key] = &deskResult[calendar.Event]{items: events, loaded: loaded, attempt: loaded}
			}
			cache.mu.Unlock()
		}
	}
	return cache.get(key, func() ([]calendar.Event, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		events, err := s.eng.ExchangeEvents(ctx, key.name, start, end)
		if err != nil {
			return nil, deskReadProblem(err)
		}
		current := s.eng.DeskMailConfig(key.name)
		if current == nil || deskMailboxKey(key.name, current) != scope {
			return nil, "Подключение изменилось."
		}
		if err := s.eng.Store().IndexMeetings(key.name, start, end, events); err != nil {
			log.Print("Не удалось обновить локальный указатель встреч")
		}
		if err := s.eng.Store().SaveMeetingSnapshot(key.name, identity, start, end, time.Now(), events); err != nil {
			log.Print("Не удалось сохранить снимок календаря")
		}
		return events, ""
	})
}

func (s *Server) warmMeetings(scope deskSourceKey) {
	if scope.auth != store.AuthEWS {
		return
	}
	now := s.calendarTime()
	from, to := meetingPeriod(now, now)
	s.meetingData(scope, from, to)
}

func overlapsMeeting(e calendar.Event, from, to time.Time) bool {
	if e.AllDay {
		return e.StartDate < to.Format(time.DateOnly) && e.EndDate > from.Format(time.DateOnly)
	}
	return e.Start.Before(to) && e.End.After(from)
}

func (s *Server) deskExchange(doc *Document, from, to time.Time, visible []calendar.Event) []calendar.Event {
	var reports []string
	now := s.calendarTime()
	seen := map[string]bool{}
	configs := s.eng.DeskMailConfigs()
	for _, name := range slices.Sorted(maps.Keys(configs)) {
		conf := configs[name]
		if conf == nil || conf.Auth != store.AuthEWS {
			continue
		}
		scope := deskMailboxKey(name, conf)
		for start, end := meetingPeriod(now, from); start.Before(to); start, end = end, end.AddDate(1, 0, 0) {
			result := s.meetingData(scope, start, end)
			for _, event := range result.items {
				if !seen[event.ID] && overlapsMeeting(event, from, to) {
					seen[event.ID] = true
					visible = append(visible, event)
				}
			}
			status := ""
			switch {
			case result.loading:
				status = "Обновляем встречи…"
			case result.problem != "":
				status = name + " · " + result.problem
				if !result.loaded.IsZero() {
					status += " Данные на " + result.loaded.Local().Format("02.01 15:04") + "."
				}
			default:
				status = "Обновлено в " + result.loaded.Local().Format("15:04")
			}
			if !slices.Contains(reports, status) {
				reports = append(reports, status)
			}
		}
	}
	if len(reports) > 0 {
		doc.ToolbarMenu = append(doc.ToolbarMenu, Action{Action: "desk_refresh_exchange", Label: "Обновить календарь"})
		doc.Subheading += " · " + strings.Join(reports, " · ")
		slices.SortStableFunc(visible, func(a, b calendar.Event) int {
			if a.AllDay != b.AllDay {
				if a.AllDay {
					return -1
				}
				return 1
			}
			return a.Start.Compare(b.Start)
		})
	}
	return visible
}

func (s *Server) deskAppointment(doc *Document, id string) {
	doc.Heading = "Встреча Exchange"
	doc.Tabs = nil
	doc.Components = []Component{backCrumb(calendarScreen, "Календарь", "Встреча")}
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
				if e.ID == id {
					found, updated = e, r.loaded
					break
				}
			}
		}
		cache.mu.Unlock()
	}
	if updated.IsZero() {
		doc.Components = append(doc.Components, emptyState("Встреча недоступна", "Вернитесь в календарь и обновите встречи Exchange.", "calendar"))
		return
	}
	doc.Heading = found.Title
	doc.Subheading = strings.TrimPrefix(found.Calendar, "ews:") + " · Exchange · только чтение"
	doc.Components[0] = backCrumb("calendar:day~"+eventDay(found).Format(time.DateOnly), "Календарь", "Встреча")
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: dayTitle(eventDay(found)), Caption: eventSpan(found), Meta: found.Place})
}
