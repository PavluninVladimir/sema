package api

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) deskExchange(doc *Document, from, to time.Time, visible []calendar.Event) []calendar.Event {
	var reports []string
	for _, a := range s.eng.Accounts() {
		conf := s.eng.MailConf(a.Name)
		if conf.Auth != store.AuthEWS {
			continue
		}
		key := sourceKey(a.Name, conf)
		key.from, key.to = from, to
		result := s.deskData.meetings.get(key, func() ([]calendar.Event, string) {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			events, err := s.eng.ExchangeEvents(ctx, key.name, from, to)
			if err != nil {
				return nil, deskReadProblem(err)
			}
			if current := s.eng.DeskMailConfig(key.name); current != nil && sourceKey(key.name, current) == sourceKey(key.name, conf) {
				if err := s.eng.Store().IndexMeetings(key.name, from, to, events); err != nil {
					log.Print("Не удалось обновить локальный указатель встреч")
				}
			}
			return events, ""
		})
		visible = append(visible, result.items...)
		status := ""
		switch {
		case result.loading:
			status = "Обновляем встречи…"
		case result.problem != "":
			status = a.Name + " · " + result.problem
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
	for _, a := range s.eng.Accounts() {
		c := s.eng.MailConf(a.Name)
		if c.Auth != store.AuthEWS {
			continue
		}
		scope := sourceKey(a.Name, c)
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
