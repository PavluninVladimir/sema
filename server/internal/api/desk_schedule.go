package api

import (
	"context"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Only the invitation in this mailbox can supply the EWS id and change key.
// Extra addresses are for comparison and never enter a meeting update.
func (s *Server) deskSchedule(ctx context.Context, q deskQuestion, boxes map[string]*store.MailConf) (a deskAnswer) {
	day, err := time.ParseInLocation(time.DateOnly, q.Day, time.Local)
	if err != nil {
		a.Status = "Проверьте дату."
		return
	}
	box := boxes[q.Account]
	if box == nil || box.Auth != store.AuthEWS {
		a.Status = "Выберите подключение Exchange."
		return
	}
	event, loaded := s.cachedAppointment(q.Fields["event"])
	if loaded.IsZero() || event.Calendar != "ews:"+q.Account || !event.ExchangeMeeting || event.InviteStatus == "Cancelled" || meetingStamp(event) != q.Fields["version"] {
		a.Status = "Обновите приглашение в календаре."
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var people []ews.Person
	if q.Fields["extra_only"] != "true" {
		people, err = s.eng.DeskMeetingPeople(ctx, q.Account, event.RemoteID, event.RemoteVersion)
		if err != nil {
			a.Status = "Не удалось загрузить состав встречи. Обновите календарь."
		}
	}
	self := []string{box.Username, q.Account}
	if accounts, e := s.eng.Store().Accounts(); e == nil {
		for _, acc := range accounts {
			if acc != nil && acc.Name == q.Account {
				self = append(self, acc.Email)
			}
		}
	}
	for _, p := range people {
		if p.Email == "" {
			a.Status = "Для части участников Exchange не указал адрес."
			break
		}
	}
	for _, extra := range q.Events {
		if ews.SMTPAddress(extra.Email) {
			people = append(people, ews.Person{Name: deskExcerpt(extra.Title, 100), Email: extra.Email})
		}
	}
	a.Sources = uniqueGuests(people, self)
	if len(a.Sources) > ews.MaxCalendars {
		a.Sources = a.Sources[:ews.MaxCalendars]
		a.Status = "Показаны первые 100 участников."
	}
	if len(a.Sources) == 0 {
		if a.Status == "" {
			a.Status = "Нет доступных адресов. Добавьте коллегу для сравнения."
		}
		return
	}
	emails := make([]string, len(a.Sources))
	for i, p := range a.Sources {
		emails[i] = p.Email
	}
	slots, err := s.eng.DeskDaySlots(ctx, q.Account, emails, day)
	if err != nil || len(slots) != len(emails) {
		a.Status = "Занятость недоступна. Проверьте подключение к Exchange."
		return
	}
	for i := range slots {
		a.Sources[i].Slots = slots[i]
	}
	return
}

func uniqueGuests(people []ews.Person, self []string) []deskCitation {
	seen := map[string]bool{}
	for _, address := range self {
		seen[strings.ToLower(address)] = true
	}
	var out []deskCitation
	for _, p := range people {
		key := strings.ToLower(p.Email)
		if seen[key] || !ews.SMTPAddress(p.Email) {
			continue
		}
		seen[key] = true
		if p.Name == "" {
			p.Name = p.Email
		}
		out = append(out, deskCitation{Title: p.Name, Email: p.Email})
	}
	return out
}
