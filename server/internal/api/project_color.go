package api

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

var baseThemes = []meetingColor{{"red", "Красный", ""}, {"gold", "Золотой", ""}, {"green", "Зелёный", ""}, {"blue", "Синий", ""}, {"purple", "Фиолетовый", ""}, {"pink", "Розовый", ""}}

// Every row runs through the same twelve hues, from pale to dark.
var projectSwatches = func() []string {
	out := slices.Clone(extraSwatches)
	for _, pair := range [][2]int{{252, 205}, {250, 161}, {248, 111}, {239, 62}, {219, 22}, {181, 19}, {151, 17}, {122, 15}, {92, 14}, {65, 11}} {
		hi, lo := pair[0], pair[1]
		mid := (hi + lo) / 2
		for _, rgb := range [][3]int{{hi, lo, lo}, {hi, mid, lo}, {hi, hi, lo}, {mid, hi, lo}, {lo, hi, lo}, {lo, hi, mid}, {lo, hi, hi}, {lo, mid, hi}, {lo, lo, hi}, {mid, lo, hi}, {hi, lo, hi}, {hi, lo, mid}} {
			out = append(out, fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]))
		}
	}
	return out
}()

func validProjectColor(key string) bool {
	if key == "" || slices.Contains(projectSwatches, key) {
		return true
	}
	for _, t := range baseThemes {
		if t.key == key {
			return true
		}
	}
	return false
}
func projectColorField(key string) Field {
	f := pick("meeting_color", "Цвет проекта", key, "")
	f.Hint = "В календаре проекта появятся встречи с этим цветом."
	f.OptionLabels = []string{"Без цвета"}
	for _, t := range baseThemes {
		f.Options = append(f.Options, t.key)
		f.OptionLabels = append(f.OptionLabels, t.title)
	}
	f.Options = append(f.Options, projectSwatches...)
	f.OptionLabels = append(f.OptionLabels, projectSwatches...)
	return f
}

// Project labels are derived, never written into the user's calendar color names.
func (s *Server) meetingPalette() []meetingColor {
	colors := s.deskColors()
	projects, err := s.eng.Store().PersonalProjects()
	if err != nil {
		return colors
	}
	for _, p := range projects {
		k := p.MeetingColor
		if k == "" || !validProjectColor(k) {
			continue
		}
		i := slices.IndexFunc(colors, func(c meetingColor) bool { return c.key == k })
		if i < 0 {
			colors = append(colors, meetingColor{k, p.Name, p.Name})
			continue
		}
		if colors[i].description != "" {
			colors[i].description += " · "
		}
		colors[i].description += p.Name
	}
	return colors
}
func (s *Server) projectEvents(doc *Document, from, to time.Time, project, query string) ([]calendar.Event, error) {
	if project == "" || !(doc.deskLive || doc.pwaLive) {
		return nil, nil
	}
	events, err := s.eng.Store().CalendarEvents(from, to)
	if err != nil {
		return nil, err
	}
	sources := map[string]bool{"local": true}
	if cols, err := s.googleCalendarCollections(); err == nil {
		for _, c := range cols {
			sources[c.Key()] = true
		}
	}
	events = slices.DeleteFunc(events, func(e calendar.Event) bool { return !sources[e.Calendar] })
	events = s.deskExchange(doc, from, to, events)
	idx, err := s.meetingIndex()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	query = strings.ToLower(strings.TrimSpace(query))
	return slices.DeleteFunc(events, func(e calendar.Event) bool {
		if idx.project(e).ID != project || e.InviteStatus == "Cancelled" || !strings.Contains(strings.ToLower(e.Title+" "+e.Place), query) {
			return true
		}
		id := e.Calendar + "\x00" + e.ID
		if seen[id] {
			return true
		}
		seen[id] = true
		return false
	}), nil
}
func appendProjectMeetings(doc *Document, events []calendar.Event, day string) {
	section := Component{Type: "section", Title: "Встречи проекта"}
	for _, e := range events {
		if day != "" {
			d, err := time.ParseInLocation(time.DateOnly, day, time.Local)
			if err != nil || !overlapsMeeting(e, d, d.AddDate(0, 0, 1)) {
				continue
			}
		}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: e.Title, Caption: ruDateShort(eventDay(e)) + " · " + eventSpan(e), Actions: []Action{calendarLink("calendar:event~"+e.ID, "Открыть")}})
	}
	if len(section.Children) == 0 {
		section.Children = append(section.Children, Component{Type: "text", Style: "secondary", Text: "В этом периоде нет встреч проекта."})
	}
	doc.Components = append(doc.Components, section)
}
