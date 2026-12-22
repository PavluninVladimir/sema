package api

import "testing"

func TestDeskWorkWeek(t *testing.T) {
	s, _ := testServer(t)
	const target = "calendar:week~2026-12-23"
	screen := func(route string) []Component {
		t.Helper()
		d, err := s.buildScreenForPhone(route, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		return d.Components
	}
	if got := len(screen(target)[1].Columns); got != 7 {
		t.Fatalf("default %d", got)
	}
	req := actionRequest{desk: true, Action: "desk_save_hours", Target: target, Params: map[string]string{"hours_from": "09:00", "hours_to": "18:00", "weekdays_only": "true"}}
	if got, err := s.execute(req); err != nil || got != target {
		t.Fatal(got, err)
	}
	if f := screen("calendar:hours~" + target)[1].Fields[1]; f.Value != "true" || f.Name != "weekdays_only" {
		t.Fatal(f)
	}
	doc := screen(target)
	grid := doc[1]
	if len(grid.Columns) != 5 || len(grid.Children) != 5 || grid.Children[0].ID != "2026-12-21" || grid.Children[4].ID != "2026-12-25" {
		t.Fatal(grid.Columns, grid.Children[0].ID)
	}
	if got := doc[0].Actions[2].Target; got != "calendar:week~2026-12-28" {
		t.Fatal(got)
	}
	if d := screen("calendar:day~2026-12-26")[1]; len(d.Children) != 1 || d.Children[0].ID != "2026-12-26" {
		t.Fatal("Saturday unavailable")
	}
	if d := screen("calendar:month~2026-12-26")[1]; len(d.Columns) != 7 {
		t.Fatal("month lost weekend")
	}
	req.Params["weekdays_only"] = "false"
	if _, err := s.execute(req); err != nil || len(screen(target)[1].Children) != 7 {
		t.Fatal("reset", err)
	}
}
