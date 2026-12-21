package api

import (
	"fmt"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// Дни и события отбираются так же, как для обычной сетки. Каждая
// колонка содержит одинаковые часы, в том числе за пределами рабочего
// дня, если там есть встречи. Совпадающие встречи остаются отдельными.
func calendarHours(from, to, now time.Time, events []calendar.Event, chosen string) Component {
	grid := calendarGrid(from, to, now, events, false)
	offset := (int(from.Weekday()) + 6) % 7
	grid.Children = grid.Children[offset:]
	grid.Columns = grid.Columns[offset : offset+len(grid.Children)]
	grid.Style = "calendar-hours"
	byLink := make(map[string]calendar.Event, len(events))
	for _, e := range events {
		byLink["calendar:event~"+e.ID] = e
	}
	first, last := 8, 19
	allDay := false
	columns := make([]map[int][]Component, len(grid.Children))
	for i, day := range grid.Children {
		start := from.AddDate(0, 0, i)
		end := start.AddDate(0, 0, 1)
		columns[i] = make(map[int][]Component)
		for _, row := range day.Children {
			event := byLink[row.Actions[0].Target]
			hour := -1
			if event.AllDay {
				allDay = true
			} else {
				begin, finish := event.Start.In(from.Location()), event.End.In(from.Location())
				if begin.Before(start) {
					begin = start
				}
				hour = begin.Hour()
				first = min(first, hour)
				stop := finish.Format("15:04")
				if !finish.Before(end) {
					stop = "24:00"
					finish = end
				}
				last = max(last, hour, finish.Add(-time.Nanosecond).Hour())
				row.Text = begin.Format("15:04") + "–" + stop
			}
			columns[i][hour] = append(columns[i][hour], row)
		}
	}
	for i := range grid.Children {
		d := &grid.Children[i]
		if d.ID == chosen {
			d.Level = "selected"
		}
		d.Actions = []Action{calendarLink("calendar:new~"+d.ID, "Создать событие, "+d.Title)}
		d.Children = nil
		if allDay {
			d.Children = append(d.Children, Component{Type: "row", Text: "Весь день", Children: columns[i][-1]})
		}
		for h := first; h <= last; h++ {
			clock := fmt.Sprintf("%02d:00", h)
			d.Children = append(d.Children, Component{Type: "row", Text: clock, Children: columns[i][h],
				Actions: []Action{calendarLink("calendar:new~"+d.ID+"T"+clock, "Создать событие, "+d.Title+", "+clock)}})
		}
	}
	return grid
}
