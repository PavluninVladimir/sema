package api

import (
	"testing"
	"time"
)

func TestDeskProductionDays(t *testing.T) {
	for _, y := range []int{2026, 2027, 2028} {
		start := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local)
		g := calendarYear(start, start, nil)
		markProductionDays(&g, y)
		working := 0
		for _, m := range g.Children {
			for i, d := range m.Children {
				if d.ID != "" && (d.Level == "workday" || i%7 < 5 && d.Level != "holiday") {
					working++
				}
			}
		}
		if y != 2028 && (working != 247 || g.Caption == "") {
			t.Fatal(y, working)
		}
		if y == 2028 && g.Caption != "" {
			t.Fatal("unpublished year")
		}
	}
}
