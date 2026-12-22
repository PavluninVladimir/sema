package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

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
	return colors
}
func (s *Server) deskColorForm(doc *Document, value string) {
	doc.Tabs = nil
	doc.Heading = "Цвета встреч"
	doc.Subheading = "Назовите темы, например «Архитектура» или «Проекты». Для пустых полей останутся названия цветов."
	back := hourReturn(value)
	form := Component{Type: "form", ID: "calendar-colors", Submit: &Action{Action: "desk_save_colors", Target: back, Label: "Сохранить", Style: "primary"}}
	for _, color := range s.deskColors() {
		form.Fields = append(form.Fields, Field{Type: "text", Name: color.key, Label: color.title, Value: color.description})
	}
	doc.Components = []Component{backCrumb(back, "Календарь", doc.Heading), form}
}
func (s *Server) saveDeskColors(req actionRequest) (string, error) {
	values := map[string]string{}
	for _, color := range s.deskColors() {
		label := strings.TrimSpace(req.Params[color.key])
		if utf8.RuneCountInString(label) > 48 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("для цвета «%s» укажите одну строку до 48 знаков", color.title)
		}
		if label != "" {
			values[color.key] = label
		}
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return hourReturn(req.Target), s.eng.Store().SetSetting(colorNamesKey, string(raw))
}
