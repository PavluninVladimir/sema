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
		seen := make(map[string]int)
		unique := make([]calendar.Event, 0, len(events))
		for _, event := range events {
			if i, ok := seen[event.ID]; ok && event.ID != "" {
				unique[i] = event
				continue
			}
			seen[event.ID] = len(unique)
			unique = append(unique, event)
		}
		events = unique
		// Не применяем результат запроса, начатого до локального переноса.
		s.calendarMu.Lock()
		prior := cache.get(key, nil)
		if !prior.invalidated {
			err = s.eng.Store().SyncExchangeMeetings(key.name, prior.items, events)
		}
		s.calendarMu.Unlock()
		if prior.invalidated {
			return nil, ""
		}
		if err != nil {
			return nil, "Не удалось обновить связи календаря и задач."
		}
		active := make([]calendar.Event, 0, len(events))
		for _, event := range events {
			if event.InviteStatus != "Cancelled" {
				active = append(active, event)
			}
		}
		if err := s.eng.Store().IndexMeetings(key.name, start, end, active); err != nil {
			log.Print("Не удалось обновить локальный указатель встреч")
		}
		if err := s.eng.Store().SaveMeetingSnapshot(key.name, identity, start, end, time.Now(), events); err != nil {
			log.Print("Не удалось сохранить снимок календаря")
		}
		s.warmMeetingContent(scope, active)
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

func (s *Server) deskExchange(doc *Document, from, to time.Time, visible []calendar.Event, indicator ...*Component) []calendar.Event {
	var loading, failed bool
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
					if event.InviteStatus == "Cancelled" {
						if len(indicator) > 0 && s.eng.Store().Setting("desk.reply."+meetingStamp(event), "") != "dismissed" {
							date := event.Start.Local().Format("02.01.2006 · 15:04")
							if event.AllDay {
								date = event.StartDate + " · Весь день"
							}
							card := Component{Type: "row", Style: "cancelled", ID: meetingStamp(event), Role: event.Calendar, Title: event.Title, Text: date, Detail: event.InviteOrganizer, Actions: []Action{{Action: "desk_dismiss_cancellation", Target: event.ID, Label: "Скрыть"}}}
							indicator[0].Children = append(indicator[0].Children, card)
						}
						continue
					}
					visible = append(visible, event)
				}
			}
			status := ""
			switch {
			case result.loading:
				loading = true
				status = "Обновляем встречи…"
			case result.problem != "":
				failed = true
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
		if len(indicator) > 0 {
			indicator[0].Subtitle = strings.Join(reports, " · ")
			if loading {
				indicator[0].Level = "loading"
			} else if failed {
				indicator[0].Level = "error"
			}
		}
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
	found, updated := s.cachedAppointment(id)
	if updated.IsZero() {
		doc.Components = append(doc.Components, emptyState("Встреча недоступна", "Вернитесь в календарь и обновите встречи Exchange.", "calendar"))
		return
	}
	doc.Heading = found.Title
	doc.Subheading = strings.TrimPrefix(found.Calendar, "ews:") + " · Exchange"
	if s.deskMoveKind(found) == "" {
		doc.Subheading += " · только чтение"
	} else {
		doc.Subheading += " · время можно изменить в сетке календаря"
	}
	doc.Components[0] = backCrumb("calendar:day~"+eventDay(found).Format(time.DateOnly), "Календарь", "Встреча")
	doc.Components = append(doc.Components, Component{Type: "row", Style: "meeting-time", Subtitle: dayTitle(eventDay(found)), Caption: eventSpan(found), Meta: compactMeetingPlace(found.Place)})
	s.meetingMaterials(doc, found)
}
