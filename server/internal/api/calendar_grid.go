package api

import (
	"fmt"
	"strconv"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// Сетка и повестка получают одни и те же видимые события. Последний день
// интервала не входит в него, в том числе у событий на весь день.
func calendarGrid(from, to, now time.Time, events []calendar.Event, month bool) Component {
	grid := Component{Type: "section", Style: "calendar-week", Title: periodText(from, to.AddDate(0, 0, -1)), Columns: []string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"}}
	if month {
		grid.Style = "calendar-month"
	}
	for i := 0; i < (int(from.Weekday())+6)%7; i++ {
		grid.Children = append(grid.Children, Component{})
	}
	today := now.In(from.Location()).Format(time.DateOnly)
	for date := from; date.Before(to); date = date.AddDate(0, 0, 1) {
		id := date.Format(time.DateOnly)
		next := date.AddDate(0, 0, 1)
		day := Component{ID: id, Title: dayTitle(date), Text: strconv.Itoa(date.Day())}
		if id == today {
			day.Style = "today"
		}
		if month {
			day.Actions = []Action{calendarLink("calendar:week~"+id, day.Title)}
		}
		count := 0
		for _, e := range events {
			label := "Весь день"
			if e.AllDay {
				if id < e.StartDate || id >= e.EndDate {
					continue
				}
			} else {
				if !e.Start.Before(next) || !e.End.After(date) {
					continue
				}
				label = e.Start.In(date.Location()).Format("15:04")
				if e.Start.Before(date) {
					label = "С 00:00"
				}
			}
			count++
			if month && count > 3 {
				continue
			}
			day.Children = append(day.Children, Component{Title: e.Title, Text: label, Actions: []Action{calendarLink("calendar:event~"+e.ID, e.Title)}})
		}
		if month {
			day.Caption = fmt.Sprintf("%s, событий %d", day.Title, count)
		}
		grid.Children = append(grid.Children, day)
	}
	return grid
}

// Мини-календари используют тот же расчёт границ дня и видимости событий.
// В годовом обзоре достаточно отметки, сами события открываются в дне.
func calendarYear(from, now time.Time, visible []calendar.Event) Component {
	names := [...]string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь", "Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"}
	year := Component{Type: "section", Style: "calendar-year"}
	for n, name := range names {
		start := from.AddDate(0, n, 0)
		grid := calendarGrid(start, start.AddDate(0, 1, 0), now, visible, true)
		grid.Title = name
		grid.Actions = []Action{calendarLink("calendar:month~"+start.Format(time.DateOnly), name)}
		for j := range grid.Children {
			d := &grid.Children[j]
			if d.ID == "" {
				continue
			}
			if len(d.Children) > 0 {
				d.Dot = "info"
			}
			d.Children = nil
			d.Actions = []Action{calendarLink("calendar:day~"+d.ID, d.Title)}
		}
		year.Children = append(year.Children, grid)
	}
	return year
}
