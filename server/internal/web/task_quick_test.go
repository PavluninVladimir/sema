package web

import (
	"strings"
	"testing"
)

func TestQuickTaskPlacement(t *testing.T) {
	for _, tc := range []struct {
		addr string
		day  *DayView
		want int
	}{
		{"tasks:personal", nil, 1}, {"tasks:personal~working@p", nil, 1}, {"tasks:personal~done", nil, 1},
		{"tasks:personal~hub:list:filters@p", nil, 1}, {"tasks:personal~today:2026-12-30", &DayView{}, 1},
		{"tasks:personal~wiki", nil, 0}, {"tasks:personal~edit:task", nil, 0}, {"tasks:personal~hub:incoming", nil, 0},
	} {
		h, err := Render(Screen{Addr: tc.addr, Day: tc.day})
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{`class="task-quick"`, `aria-describedby="quick-task-help"`, `role="status" aria-live="polite" aria-atomic="true"`, `data-quick-cancel`} {
			if n := strings.Count(string(h), marker); n != tc.want {
				t.Errorf("%s: %s occurred %d times, want %d", tc.addr, marker, n, tc.want)
			}
		}
	}
}

func TestQuickTaskEditorKeepsIndependentReminderAndSignal(t *testing.T) {
	var fields []Field
	for _, name := range []string{"title", "signal_date", "signal_time", "signal_mode", "details", "reminder", "extra"} {
		field := Field{Kind: "text", Name: name, AnchorID: name}
		if name == "reminder" {
			field.Value = "За день"
		}
		fields = append(fields, field)
	}
	h, err := RenderFragment([]Block{{Kind: "форма", ID: "personal-task", Fields: fields, Buttons: []Button{{Name: "Сохранить", Action: "personal_save"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range fields {
		if strings.Count(string(h), `name="`+field.Name+`"`) != 1 {
			t.Fatalf("field %s missing or duplicated: %s", field.Name, h)
		}
	}
	for _, marker := range []string{"Напоминания · За день в 09:00", "Отдельный сигнал", "personal_save|", `class="form-actions"`} {
		if strings.Count(string(h), marker) != 1 {
			t.Errorf("missing or duplicate %q", marker)
		}
	}
}
