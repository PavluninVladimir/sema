package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"time"
)

// A sparse snapshot for the mail sidebar. No hour grid, empty placeholders
// or create buttons are sent. An absent date inside [ID, Meta) is empty.
func deskAgenda(from, to time.Time, events []calendar.Event) Component {
	block := Component{Type: "section", Style: "calendar-agenda", ID: from.Format(time.DateOnly), Meta: to.Format(time.DateOnly)}
	days := make(map[string]int)
	for _, event := range events {
		begin, finish := event.Start.In(from.Location()), event.End.In(from.Location())
		if event.AllDay {
			var err error
			begin, err = time.ParseInLocation(time.DateOnly, event.StartDate, from.Location())
			if err != nil {
				continue
			}
			finish, err = time.ParseInLocation(time.DateOnly, event.EndDate, from.Location())
			if err != nil {
				continue
			}
		}
		day := time.Date(begin.Year(), begin.Month(), begin.Day(), 0, 0, 0, 0, from.Location())
		if day.Before(from) {
			day = from
		}
		for ; day.Before(to) && day.Before(finish); day = day.AddDate(0, 0, 1) {
			label := "Весь день"
			if !event.AllDay {
				start, end := begin.Format("15:04"), finish.Format("15:04")
				if begin.Before(day) {
					start = "00:00"
				}
				if !finish.Before(day.AddDate(0, 0, 1)) {
					end = "24:00"
				}
				label = start + "–" + end
			}
			id := day.Format(time.DateOnly)
			i, ok := days[id]
			if !ok {
				i = len(block.Children)
				days[id] = i
				block.Children = append(block.Children, Component{Type: "section", ID: id})
			}
			d := &block.Children[i]
			d.Children = append(d.Children, Component{Type: "row", Title: event.Title, Text: label, Actions: []Action{calendarLink("calendar:event~"+event.ID, "Открыть")}})
		}
	}
	return block
}
