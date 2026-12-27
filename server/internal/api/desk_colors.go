package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The stored key doubles as a portable sRGB swatch in the Desk document.
var extraSwatches = []string{
	"#941b38", "#df4754", "#ff7542", "#eb941c", "#cab024", "#9baa25",
	"#48842b", "#179653", "#099c8e", "#04aaca", "#297dbd", "#3249a4",
	"#5546b6", "#ac62d0", "#bc388d", "#e76a9d", "#af7249", "#78513e",
	"#56687b", "#8997a7", "#686867", "#292e39", "#6a3545", "#254639",
}

func (s *Server) hasMeetingColor(key string) bool {
	if key == "" {
		return true
	}
	for _, v := range s.deskColors() {
		if v.key == key {
			return true
		}
	}
	return false
}

const colorNamesKey = "desk.calendar.color_names"

type meetingColor struct{ key, title, description string }

func (s *Server) deskColors() []meetingColor {
	colors := []meetingColor{{"red", "Красный", ""}, {"gold", "Золотой", ""}, {"green", "Зелёный", ""}, {"blue", "Синий", ""}, {"purple", "Фиолетовый", ""}, {"pink", "Розовый", ""}}
	var names map[string]string
	if json.Unmarshal([]byte(s.eng.Store().Setting(colorNamesKey, "{}")), &names) == nil {
		for i := range colors {
			colors[i].description = names[colors[i].key]
		}
	}
	for _, key := range extraSwatches {
		if names[key] != "" {
			colors = append(colors, meetingColor{key, names[key], names[key]})
		}
	}
	return colors
}
func (s *Server) deskColorForm(doc *Document, value string) {
	doc.Tabs = nil
	doc.Heading = "Цвета встреч"
	doc.Subheading = "Выберите свободный оттенок и укажите название темы. Названия уже назначенных цветов можно менять."
	back := hourReturn(value)
	form := Component{Type: "form", ID: "calendar-colors", Submit: &Action{Action: "desk_save_colors", Target: back, Label: "Сохранить", Style: "primary"}}
	taken := map[string]bool{}
	for _, color := range s.deskColors() {
		taken[color.key] = true
		form.Fields = append(form.Fields, Field{Type: "text", Name: color.key, Label: color.title, Value: color.description})
	}
	var options []string
	for _, key := range extraSwatches {
		if !taken[key] {
			options = append(options, key)
		}
	}
	if len(options) > 0 {
		form.Fields = append(form.Fields, Field{Type: "picker", Name: "new_color", Label: "Добавить цвет", Options: options}, Field{Type: "text", Name: "new_name", Label: "Название новой темы", Hint: "Например, Архитектура"})
	}
	doc.Components = []Component{backCrumb(back, "Календарь", doc.Heading), form}
}
func (s *Server) saveDeskColors(req actionRequest) (string, error) {
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	values := map[string]string{}
	for _, color := range s.deskColors() {
		raw, exists := req.Params[color.key]
		label := strings.TrimSpace(raw)
		if !exists || strings.HasPrefix(color.key, "#") && label == "" {
			label = color.description
		}
		if utf8.RuneCountInString(label) > 48 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("для цвета «%s» укажите одну строку до 48 знаков", color.title)
		}
		if label != "" {
			values[color.key] = label
		}
	}
	key, name := req.Params["new_color"], strings.TrimSpace(req.Params["new_name"])
	if key != "" || name != "" {
		if !slices.Contains(extraSwatches, key) || values[key] != "" {
			return "", fmt.Errorf("выберите свободный цвет в палитре")
		}
		if name == "" || utf8.RuneCountInString(name) > 48 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("введите название новой темы до 48 знаков")
		}
		values[key] = name
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return hourReturn(req.Target), s.eng.Store().SetSetting(colorNamesKey, string(raw))
}
