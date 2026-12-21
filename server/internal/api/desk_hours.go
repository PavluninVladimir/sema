package api

import (
	"fmt"
	"strings"
	"time"
)

const deskHoursKey = "desk.calendar.hours"
const deskHoursDefault = "09:00-18:00"

func workSpan(start, end string) (string, error) {
	parse := func(s string) (string, error) {
		t, err := time.Parse("15:04", strings.TrimSpace(s))
		if err != nil {
			return "", fmt.Errorf("укажите время в формате ЧЧ:ММ, например 09:00")
		}
		return t.Format("15:04"), nil
	}
	a, err := parse(start)
	if err != nil {
		return "", err
	}
	b := strings.TrimSpace(end)
	if b != "24:00" {
		b, err = parse(b)
		if err != nil {
			return "", err
		}
	}
	if b <= a {
		return "", fmt.Errorf("окончание рабочего дня должно быть позже начала")
	}
	return a + "-" + b, nil
}

func (s *Server) workHours() string {
	a, b, _ := strings.Cut(s.eng.Store().Setting(deskHoursKey, deskHoursDefault), "-")
	if v, err := workSpan(a, b); err == nil {
		return v
	}
	return deskHoursDefault
}

func hourReturn(value string) string {
	part, day, _ := strings.Cut(value, "~")
	if part != "calendar:day" && part != "calendar:week" && part != "calendar:month" && part != "calendar:year" {
		return calendarScreen
	}
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return calendarScreen
	}
	return value
}
func (s *Server) deskHoursForm(doc *Document, value string) {
	doc.Tabs = nil
	doc.Heading = "Рабочие часы"
	doc.Subheading = "Остальное время выделено серым. В эти часы тоже можно создавать и открывать события."
	back := hourReturn(value)
	doc.Components = []Component{backCrumb(back, "Календарь", "Рабочие часы"),
		{Type: "form", ID: "desk-hours", Fields: []Field{{Type: "timespan", Name: "hours", Label: "Рабочий день", Value: s.workHours(), Hint: "Укажите местное время в формате ЧЧ:ММ."}},
			Submit: &Action{Action: "desk_save_hours", Label: "Сохранить", Target: back, Style: "primary"}}}
}
func (s *Server) deskSaveHours(req actionRequest) (string, error) {
	if req.Action != "desk_save_hours" || !req.desk {
		return "", errUnhandled
	}
	span, err := workSpan(req.Params["hours_from"], req.Params["hours_to"])
	if err != nil {
		return "", err
	}
	return hourReturn(req.Target), s.eng.Store().SetSetting(deskHoursKey, span)
}
