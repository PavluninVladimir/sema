package api

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func meetingKey(e calendar.Event) store.MeetingKey {
	return store.MeetingKey{Source: e.Calendar, Event: e.ID}
}

type meetingIndex struct {
	links    map[store.MeetingKey]store.MeetingBinding
	themes   map[string]string
	projects map[string]store.PersonalProject
	legacy   map[string]string
}

func (s *Server) meetingIndex() (meetingIndex, error) {
	var idx meetingIndex
	projects, err := s.eng.Store().PersonalProjects()
	if err != nil {
		return idx, err
	}
	idx.projects = map[string]store.PersonalProject{"": {Name: "Общий"}}
	idx.legacy = map[string]string{}
	for _, p := range projects {
		idx.projects[p.ID] = p
		if p.MeetingColor != "" {
			if _, found := idx.legacy[p.MeetingColor]; found {
				idx.legacy[p.MeetingColor] = ""
			} else {
				idx.legacy[p.MeetingColor] = p.ID
			}
		}
	}
	idx.themes = s.meetingThemes()
	idx.links, err = s.eng.Store().MeetingBindings()
	return idx, err
}

func (idx meetingIndex) project(e calendar.Event) store.PersonalProject {
	if b, ok := idx.links[meetingKey(e)]; ok {
		if p, exists := idx.projects[b.Project]; exists {
			return p
		}
		return idx.projects[""]
	}
	color := idx.themes[meetingTheme(e)]
	p := idx.projects[idx.legacy[color]]
	p.MeetingColor = color
	return p
}

func (s *Server) linkedEvent(id string) (calendar.Event, error) {
	var e calendar.Event
	if strings.HasPrefix(id, "ews-") {
		e, _ = s.cachedAppointment(id)
	} else {
		var err error
		e, err = s.eng.Store().CalendarEvent(id)
		if err != nil {
			return e, err
		}
		if e.Calendar != "local" {
			if _, err = s.googleCalendarCollection(e.Calendar); err != nil {
				return calendar.Event{}, err
			}
		}
	}
	if e.ID == "" || e.ReservationKey != "" || e.InviteStatus == "Cancelled" {
		return calendar.Event{}, store.ErrCalendarRevision
	}
	return e, nil
}

func (s *Server) meetingLinkForm(doc *Document, id string) error {
	e, err := s.linkedEvent(id)
	if err != nil {
		return err
	}
	idx, err := s.meetingIndex()
	if err != nil {
		return err
	}
	b := idx.links[meetingKey(e)]
	projects, err := s.eng.Store().PersonalProjects()
	if err != nil {
		return err
	}
	project := pick("project", "Проект встречи", idx.project(e).ID, "")
	project.OptionLabels = []string{"Общий · по умолчанию"}
	for _, p := range projects {
		project.Options = append(project.Options, p.ID)
		project.OptionLabels = append(project.OptionLabels, p.Name)
	}
	tasks, err := s.eng.Store().PersonalTasks(false)
	if err != nil {
		return err
	}
	add := pick("add_task", "Добавить задачу", "", "")
	add.OptionLabels = []string{"Выберите задачу"}
	fields := []Field{project, add}
	linked := map[string]bool{}
	for _, t := range b.Tasks {
		linked[t.ID] = true
		fields = append(fields, Field{Type: "toggle", Name: "link_" + t.ID, Value: "true", Label: "Связана · " + t.Title})
	}
	for _, t := range tasks {
		if !linked[t.ID] {
			add.Options = append(add.Options, t.ID)
			add.OptionLabels = append(add.OptionLabels, fmt.Sprintf("№ %d · %s · %s", t.Number, t.Title, idx.projects[t.Project].Name))
		}
	}
	fields[1] = add
	doc.Heading = "Проект и задачи"
	doc.Subheading = e.Title
	doc.Components = []Component{backCrumb("calendar:event~"+id, "К встрече", doc.Heading), {Type: "text", Text: "При переносе можно изменить сроки связанных задач. При удалении встречи открытые задачи будут отменены. Документы и связи сохранятся."}, workForm("meeting-links", "", "desk_calendar_links", fmt.Sprintf("%s~%d", meetingStamp(e), b.Version), "Сохранить связи", fields...)}
	return nil
}

func (s *Server) saveMeetingLinks(req actionRequest) (string, error) {
	id, ok := strings.CutPrefix(req.Screen, "calendar:links~")
	if !ok {
		return "", store.ErrCalendarRevision
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	e, err := s.linkedEvent(id)
	if err != nil {
		return "", err
	}
	bindings, err := s.eng.Store().MeetingBindings()
	if err != nil {
		return "", err
	}
	b := bindings[meetingKey(e)]
	if req.Target != fmt.Sprintf("%s~%d", meetingStamp(e), b.Version) {
		return "", store.ErrCalendarRevision
	}
	var ids []string
	for _, t := range b.Tasks {
		if req.Params["link_"+t.ID] != "false" {
			ids = append(ids, t.ID)
		}
	}
	if add := req.Params["add_task"]; add != "" {
		ids = append(ids, add)
	}
	return req.Screen, s.eng.Store().BindMeeting(meetingKey(e), req.Params["project"], e.Title, b.Version, ids)
}

func deadlineFields(b store.MeetingBinding, days int) []Field {
	var fields []Field
	for _, t := range b.Tasks {
		if t.Done || t.Due == "" {
			continue
		}
		label := t.Title + " · " + t.Due
		if days != 0 {
			d, _ := time.Parse(time.DateOnly, t.Due)
			label += " → " + d.AddDate(0, 0, days).Format(time.DateOnly)
		}
		fields = append(fields, Field{Type: "toggle", Name: "shift_" + t.ID, Label: "Перенести срок · " + label, Value: "true"})
	}
	return fields
}

// Изменение срока или состава задач не всегда меняет версию самой связи.
// После предпросмотра нельзя сдвигать уже другой набор сроков.
func shiftStamp(b store.MeetingBinding) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(workToken([]any{b.Version, b.Tasks}))))
}

func (s *Server) meetingChange(e, next calendar.Event, remove bool, p map[string]string) (*store.MeetingChange, error) {
	days := 0
	if !remove {
		days = store.MeetingDayDelta(e, next)
		if days == 0 {
			return nil, nil
		}
	}
	bindings, err := s.eng.Store().MeetingBindings()
	if err != nil {
		return nil, err
	}
	b, ok := bindings[meetingKey(e)]
	if expected, has := p["binding_version"]; has && expected != shiftStamp(b) {
		return nil, store.ErrCalendarRevision
	}
	if !ok || b.Cancelled {
		return nil, nil
	}
	change := &store.MeetingChange{Key: meetingKey(e), Binding: b, Cancel: remove, Days: days, Skip: map[string]bool{}}
	for _, t := range b.Tasks {
		change.Skip[t.ID] = p["shift_"+t.ID] == "false"
	}
	return change, nil
}

func (s *Server) shiftForm(doc *Document, value string) error {
	parts := strings.Split(value, "~")
	if len(parts) != 4 {
		return store.ErrCalendarRevision
	}
	e, err := s.linkedEvent(parts[0])
	if err != nil || parts[1] != meetingStamp(e) {
		return store.ErrCalendarRevision
	}
	next := e
	next.Start, err = time.ParseInLocation("2006-01-02T15:04", parts[2], time.Local)
	if err != nil {
		return err
	}
	bindings, err := s.eng.Store().MeetingBindings()
	if err != nil {
		return err
	}
	b := bindings[meetingKey(e)]
	doc.Heading = "Перенести сроки задач"
	doc.Subheading = e.Title + " · " + parts[2] + " – " + parts[3]
	doc.Components = []Component{backCrumb("calendar:day~"+eventDay(e).Format(time.DateOnly), "Отмена", doc.Heading), workForm("shift-tasks", "", "desk_calendar_shift", shiftStamp(b), "Перенести встречу", deadlineFields(b, store.MeetingDayDelta(e, next))...)}
	return nil
}

func (s *Server) submitShift(req actionRequest) (string, error) {
	parts := strings.Split(req.Screen, "~")
	if len(parts) != 5 || parts[0] != "calendar:shift" || req.Params == nil {
		return "", store.ErrCalendarRevision
	}
	e, err := s.linkedEvent(parts[1])
	if err != nil {
		return "", err
	}
	req.Params["binding_version"] = req.Target
	req.Action, req.Target = "desk_calendar_move", parts[1]
	p := req.Params
	p["version"], p["start"], p["end"] = parts[2], parts[3], parts[4]
	p["scope"], p["confirmed"] = "single", "true"
	p["notify"] = strconv.FormatBool(e.ExchangeMeeting || strings.HasPrefix(e.Calendar, "google:") && len(e.Attendees) > 0)
	_, err = s.deskChangeMeeting(req)
	day, _, _ := strings.Cut(parts[3], "T")
	return "calendar:day~" + day, err
}

func (s *Server) attachMeetingLinks(doc *Document, e calendar.Event) error {
	if !doc.deskLive || e.ID == "" || e.ReservationKey != "" || e.InviteStatus == "Cancelled" {
		return nil
	}
	idx, err := s.meetingIndex()
	if err != nil {
		return err
	}
	b := idx.links[meetingKey(e)]
	label := "Проект и задачи · " + idx.project(e).Name
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: label, Actions: []Action{calendarLink("calendar:links~"+e.ID, "Изменить связи")}})
	for i := range doc.Components {
		form := &doc.Components[i]
		if form.ID == "calendar-event" {
			form.Fields = append(form.Fields, deadlineFields(b, 0)...)
		}
	}
	for i := range doc.ToolbarMenu {
		if doc.ToolbarMenu[i].Action == "calendar_delete" {
			doc.ToolbarMenu[i].Confirm += cancelNote(b)
		}
	}
	for _, t := range b.Tasks {
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: t.Title, Caption: t.Due, Actions: []Action{workGo(taskAddr(t.ID), "К задаче")}})
	}
	return nil
}

func cancelNote(b store.MeetingBinding) string {
	n := 0
	for _, t := range b.Tasks {
		if !t.Done {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" Будут отменены связанные задачи (%d). Документы и связи останутся.", n)
}
