package api

import (
	"fmt"
	"strings"
	"time"
)

const productionKey = "desk.calendar.production_ru"
const deskWeekdaysKey = "desk.calendar.weekdays_only"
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
	if part != "calendar:three" && part != "calendar:work" && part != "calendar:seven" && part != "calendar:day" && part != "calendar:week" && part != "calendar:month" && part != "calendar:year" {
		return calendarScreen
	}
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return calendarScreen
	}
	return value
}
func (s *Server) deskHoursForm(doc *Document, value string) {
	doc.Tabs = nil
	doc.Heading = "Рабочая неделя и часы"
	doc.Subheading = "Остальное время выделено серым. В эти часы тоже можно создавать и открывать события."
	back := hourReturn(value)
	doc.Components = []Component{backCrumb(back, "Календарь", doc.Heading),
		{Type: "form", ID: "desk-hours", Fields: []Field{{Type: "timespan", Name: "hours", Label: "Рабочий день", Value: s.workHours(), Hint: "Укажите местное время в формате ЧЧ:ММ."},
			{Type: "toggle", Name: "weekdays_only", Label: "Только рабочие дни", Value: s.eng.Store().Setting(deskWeekdaysKey, "false"), Hint: "В режиме «Неделя» показывать дни с понедельника по пятницу. В повестке останутся все встречи."},
			{Type: "toggle", Name: "production_ru", Label: "Производственный календарь России", Hint: "Праздники и переносы в обзоре 2026 и 2027 годов.", Value: s.eng.Store().Setting(productionKey, "true")}},
			Submit: &Action{Action: "desk_save_hours", Label: "Сохранить", Target: back, Style: "primary"}}}
}
func (s *Server) deskSaveHours(req actionRequest) (string, error) {
	if !req.desk && !browserCalendarAction(req) {
		return "", errUnhandled
	}
	if req.Action == "desk_save_colors" {
		return s.saveDeskColors(req)
	}
	if req.Action != "desk_save_hours" {
		return "", errUnhandled
	}
	span, err := workSpan(req.Params["hours_from"], req.Params["hours_to"])
	if err != nil {
		return "", err
	}
	weekdays, set := req.Params["weekdays_only"]
	if set && weekdays != "true" && weekdays != "false" {
		return "", fmt.Errorf("Выберите режим показа недели")
	}
	if flag, ok := req.Params["production_ru"]; ok {
		if flag != "true" && flag != "false" {
			return "", fmt.Errorf("Выберите календарь выходных")
		}
		if err := s.eng.Store().SetSetting(productionKey, flag); err != nil {
			return "", err
		}
	}
	if err := s.eng.Store().SetSetting(deskHoursKey, span); err != nil {
		return "", err
	}
	if set {
		err = s.eng.Store().SetSetting(deskWeekdaysKey, weekdays)
	}
	target := hourReturn(req.Target)
	if set && (strings.HasPrefix(target, "calendar:work~") || strings.HasPrefix(target, "calendar:seven~")) {
		_, date, _ := strings.Cut(target, "~")
		target = "calendar:week~" + date
	}
	return target, err
}
