package store

import (
	"database/sql"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// CalendarView раскрывает серии в диапазоне дат. Исчезновение вхождения
// не означает отмену. Внешний перенос узнаём только по однозначной паре
// одиночных событий в одном ящике, без сопоставления по теме или цвету.
func (s *Store) SyncExchangeMeetings(account string, before, after []calendar.Event) error {
	source := "ews:" + account
	single := func(events []calendar.Event) map[string]*calendar.Event {
		out := make(map[string]*calendar.Event)
		for i := range events {
			e := &events[i]
			if e.Calendar != source || e.RemoteID == "" {
				continue
			}
			if _, seen := out[e.RemoteID]; seen || e.RecurringID != "" || e.ReservationKey != "" {
				out[e.RemoteID] = nil
			} else {
				out[e.RemoteID] = e
			}
		}
		return out
	}
	old, current := single(before), single(after)
	var changes []MeetingChange
	for _, e := range after {
		if e.Calendar != source || e.ID == "" || e.ReservationKey != "" {
			continue
		}
		change := MeetingChange{Key: MeetingKey{Source: source, Event: e.ID}, Cancel: e.InviteStatus == "Cancelled"}
		prev := old[e.RemoteID]
		if prev != nil && current[e.RemoteID] != nil && prev.ID != "" && prev.ID != e.ID && prev.InviteUID == e.InviteUID && prev.InviteStatus != "Cancelled" {
			change.Key.Event = prev.ID
			change.Days = MeetingDayDelta(*prev, e)
			if !change.Cancel {
				change.ExchangeIDs = map[string]string{prev.ID: e.ID}
			}
		} else if !change.Cancel {
			continue
		}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		return nil
	}
	changed := false
	err := s.workTx(func(tx *sql.Tx) error {
		for _, change := range changes {
			applied, err := syncMeetingChange(tx, change)
			if err != nil {
				return err
			}
			changed = changed || applied
		}
		return nil
	})
	if err == nil && changed {
		s.signalChanged()
		s.touch(ScreenNotifications)
	}
	return err
}
