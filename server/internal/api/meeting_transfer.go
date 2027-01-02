package api

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func projectMoveStamp(e calendar.Event, b store.MeetingBinding, objects []store.MeetingObject) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(workToken([]any{meetingStamp(e), b.Version, objects}))))
}

func (s *Server) todayTransfer(row *Component, e calendar.Event, idx meetingIndex) error {
	if e.ReservationKey != "" {
		return nil
	}
	b := idx.links[meetingKey(e)]
	if b.Cancelled {
		return nil
	}
	var objects []store.MeetingObject
	if len(b.Tasks) > 0 {
		var err error
		objects, err = s.eng.Store().MeetingObjects(meetingKey(e))
		if err != nil {
			return err
		}
	}
	row.ID, row.Badge, row.Detail = e.ID, idx.project(e).ID, e.Calendar
	if e.Calendar == "local" {
		row.Detail = "Рабочий календарь"
		if row.Role == "mail" {
			row.Detail = "Приглашение из почты"
		}
	}
	for _, item := range objects {
		kind := "Задача"
		if item.Kind == "page" {
			kind = "Документ"
			if item.Depth > 0 {
				kind = "Вложенная страница"
			}
		} else if item.Parent != "" {
			kind = "Подзадача"
		}
		row.Children = append(row.Children, Component{Type: "row", ID: item.Key(), Title: item.Title, Caption: kind, Role: item.Kind, Meta: item.Parent, Badge: item.Root, Level: fmt.Sprint(item.Depth), Detail: idx.projects[item.Project].Name})
	}
	row.Menu = []Action{{Action: "desk_transfer_meeting", Target: projectMoveStamp(e, b, objects), Label: "Перенести"}}
	if row.Role == "work" && s.deskMoveKind(e) == "single" {
		row.Meta = meetingStamp(e)
		row.Menu = append(row.Menu, calendarLink("calendar:event~"+e.ID, "Изменить время"))
	}
	return nil
}

func (s *Server) transferMeetingProject(req actionRequest) (string, error) {
	if !(req.desk || req.pwa && req.owner) || todayReturn(req.Screen) == "" || req.Params["confirmed"] != "true" {
		return "", errUnhandled
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	e, err := s.linkedEvent(req.Params["event"])
	if err != nil {
		return "", err
	}
	st := s.eng.Store()
	bindings, err := st.MeetingBindings()
	if err != nil {
		return "", err
	}
	b := bindings[meetingKey(e)]
	objects, err := st.MeetingObjects(meetingKey(e))
	if err != nil {
		return "", err
	}
	if b.Cancelled || req.Target != projectMoveStamp(e, b, objects) {
		return "", store.ErrCalendarRevision
	}
	selected := map[string]bool{}
	for _, o := range objects {
		selected[o.Key()] = req.Params[o.Key()] == "true"
	}
	for name := range req.Params {
		if _, ok := selected[name]; !ok && (strings.HasPrefix(name, "task_") || strings.HasPrefix(name, "page_")) {
			return "", store.ErrCalendarRevision
		}
	}
	return req.Screen, st.TransferMeetingProject(meetingKey(e), e.Title, req.Params["project"], b.Version, objects, selected)
}

// Предлагаем только следующую свободную позицию в пределах рабочего дня.
// Пользователь подтверждает точное время, перенос проверяет версию события.
func (s *Server) suggestWorkMove(agenda *Component, from time.Time) {
	if agenda.Level == "error" || agenda.Subtitle != "" || from.AddDate(0, 0, 1).Before(s.calendarTime()) {
		return
	}
	begin, end, _ := strings.Cut(agenda.Meta, "-")
	parse := func(x string) int {
		if x == "24:00" {
			return 1440
		}
		t, err := time.Parse("15:04", x)
		if err != nil {
			return -1
		}
		return t.Hour()*60 + t.Minute()
	}
	span := func(row Component) (int, int) { a, b, _ := strings.Cut(row.Text, "–"); return parse(a), parse(b) }
	clock := func(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }
	for i := range agenda.Children {
		row := &agenda.Children[i]
		if row.Role != "work" || len(row.Menu) < 2 || row.Meta == "" {
			continue
		}
		a, b := span(*row)
		if a < 0 || b <= a || a < parse(agenda.Text) {
			continue
		}
		start := max(a, parse(begin))
		conflict := false
		for _, other := range agenda.Children {
			x, y := span(other)
			if other.Role == "mail" && x >= 0 && x < b && a < y {
				start = max(start, y)
				conflict = true
			}
		}
		if !conflict {
			continue
		}
		for _, other := range agenda.Children {
			x, y := span(other)
			if other.ID != row.ID && x >= 0 && x < start+b-a && start < y {
				start = y
			}
		}
		stop := start + b - a
		if stop > parse(end) || stop >= 1440 {
			continue
		}
		row.Menu[1] = Action{Action: "desk_calendar_move", Target: row.ID, Label: "Перенести", Value: row.Meta, Confirm: fmt.Sprintf("Перенести «%s» на %s–%s? Сроки задач не изменятся.", row.Title, clock(start), clock(stop)), ConfirmOK: "Перенести"}
		row.Subtitle = clock(start) + "–" + clock(stop)
	}
}
