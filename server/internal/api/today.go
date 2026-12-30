package api

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const todayScreen = personalScreen + "~today"

func todayReturn(screen string) string {
	address, ok := strings.CutPrefix(screen, personalScreen+"~")
	if !ok {
		return ""
	}
	if strings.HasPrefix(address, "edit:") || strings.HasPrefix(address, "new:date:") {
		_, address, _ = strings.Cut(address, "~")
	}
	if address == "today" {
		return todayScreen
	}
	if day, ok := strings.CutPrefix(address, "today:"); ok {
		if _, err := time.Parse(time.DateOnly, day); err == nil {
			return todayScreen + ":" + day
		}
	}
	return ""
}

// Отдельная сводка Desk. Срок — дата, время сигнала не подменяет длительность работы.
func (s *Server) todayPage(doc *Document, part string, projects []store.PersonalProject) error {
	now := s.calendarTime().In(time.Local)
	day := now.Format(time.DateOnly)
	if part != "today" {
		day = strings.TrimPrefix(part, "today:")
	}
	from, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	if err != nil {
		return errors.New("Выберите дату в календаре.")
	}
	to := from.AddDate(0, 0, 1)
	doc.Heading = "Сегодня"
	if day != now.Format(time.DateOnly) {
		doc.Heading = ruDateShort(from)
	}
	doc.Subheading = dayTitle(from)
	doc.PanelTitle = "Задачи и Вики"
	doc.ActivePanel = todayScreen
	doc.Panel = []PanelItem{
		{ID: todayScreen, Title: "Сегодня"},
		{ID: personalScreen, Title: "Все задачи"},
		{ID: hub + "board", Title: "Доска"},
		{ID: wikiScreen, Title: "Вики"},
		{ID: hub + "calendar:" + workToken(map[string]string{"day": day}), Title: "Рабочий", Group: "Календари"},
		{ID: "calendar:day~" + day, Title: "Почтовый", Group: "Календари"},
	}
	byID := map[string]store.PersonalProject{"": {Name: "Без проекта"}}

	for _, p := range projects {
		byID[p.ID] = p

		doc.Panel = append(doc.Panel, PanelItem{ID: personalScreen + "@" + p.ID, Title: p.Name, Group: "Проекты", Meta: p.MeetingColor})
	}
	doc.Panel = append(doc.Panel, PanelItem{ID: personalScreen + "~project", Title: "+ Новый проект", Group: "Проекты"})
	doc.ToolbarActions = []Action{workGo(personalScreen+"~new:date:"+day+"~"+part, "Добавить задачу")}
	week := Component{Type: "section", Style: "today-week", ID: day, Title: doc.Subheading}
	week.Actions = []Action{workGo(todayScreen+":"+from.AddDate(0, 0, -7).Format(time.DateOnly), "‹"), workGo(todayScreen, "Сегодня"), workGo(todayScreen+":"+from.AddDate(0, 0, 7).Format(time.DateOnly), "›")}
	for i := 0; i < 7; i++ {
		d := from.AddDate(0, 0, i-(int(from.Weekday())+6)%7)
		date := d.Format(time.DateOnly)
		row := Component{Type: "row", ID: date, Title: []string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"}[i], Text: strconv.Itoa(d.Day()), Actions: []Action{workGo(todayScreen+":"+date, dayTitle(d))}}
		if date == now.Format(time.DateOnly) {
			row.Style = "today"
		}
		week.Children = append(week.Children, row)
	}
	open := Component{Type: "section", Style: "today-open", Title: "К выполнению"}
	closed := Component{Type: "section", Style: "today-done", Title: "Выполнено"}
	schedule := Component{Type: "section", Style: "today-schedule", Title: "Общий обзор", Meta: s.workHours()}
	if day == now.Format(time.DateOnly) {
		schedule.Text = now.Format("15:04")
	}
	if doc.deskLive {
		schedule.ID = day
		schedule.Detail = fmt.Sprintf("Ящиков · %d", len(s.eng.DeskMailConfigs()))
		week.Menu = []Action{workGo(todayScreen+":"+from.AddDate(0, 0, -1).Format(time.DateOnly), "Предыдущий день"), workGo(todayScreen+":"+from.AddDate(0, 0, 1).Format(time.DateOnly), "Следующий день"), workGo("calendar:day~"+day, "Открыть календарь"), workGo("calendar:new~"+day, "Запланировать время")}
	}
	tasks, err := s.eng.Store().DayTasks(from)
	if err != nil {
		return err
	}
	for _, item := range tasks {
		t := item.PersonalTask
		pr := byID[t.Project]
		edit := workGo(taskAddr(t.ID)+"~"+part, "Открыть задачу")
		var times []string
		for _, sig := range item.Signals {
			at := time.Unix(sig, 0).In(time.Local).Format("15:04:05")
			times = append(times, at)
			schedule.Children = append(schedule.Children, Component{Type: "row", Style: "signal", Role: "work", Title: t.Title, Text: at, Caption: pr.Name, Tint: pr.MeetingColor, Actions: []Action{edit}})
		}
		row := Component{Type: "row", ID: t.ID, Title: t.Title, Caption: pr.Name, Tint: pr.MeetingColor, Actions: []Action{edit}}
		if t.Cancelled {
			row.Caption += " · Отменено"
			closed.Title = "Закрыто"
		}
		if len(times) > 0 {
			row.Meta = times[0]
			if len(times) > 1 {
				row.Meta += fmt.Sprintf(" +%d", len(times)-1)
			}
		}
		if t.Due != "" && t.Due != day {
			row.Caption += " · срок " + t.Due
		}
		if t.Done {
			row.Actions = append(row.Actions, Action{Action: "personal_reopen", Target: personalTarget(t), Label: "Вернуть в работу"})
		} else {
			row.Actions = append(row.Actions, Action{Action: "personal_finish", Target: personalTarget(t), Label: "Завершить"})
		}
		for _, p := range item.Pages {
			row.Actions = append(row.Actions, workGo(wikiAddr(p.ID), p.Title))
		}
		if t.Done {
			closed.Children = append(closed.Children, row)
		} else {
			open.Children = append(open.Children, row)
		}
	}
	if err := s.todayEvents(doc, &schedule, from, to); err != nil {
		return err
	}
	if doc.deskLive {
		s.suggestWorkMove(&schedule, from)
	}
	doc.Components = []Component{week, open, closed, schedule}
	return nil
}

func (s *Server) todayEvents(doc *Document, schedule *Component, from, to time.Time) error {
	events, err := s.eng.Store().CalendarEvents(from, to)
	if err != nil {
		return err
	}
	sources := map[string]bool{"local": true}
	if cols, e := s.googleCalendarCollections(); e == nil {
		for _, c := range cols {
			sources[c.Key()] = true
		}
	}
	events = slices.DeleteFunc(events, func(e calendar.Event) bool { return !sources[e.Calendar] })
	status := Component{}
	events = s.deskExchange(doc, from, to, events, &status)
	schedule.Subtitle, schedule.Level = status.Subtitle, status.Level
	idx, err := s.meetingIndex()
	if err != nil {
		return err
	}
	for _, e := range events {
		if e.InviteStatus == "Cancelled" {
			continue
		}
		days := deskAgenda(from, to, []calendar.Event{e}).Children
		if len(days) == 0 || len(days[0].Children) == 0 {
			continue
		}
		row := days[0].Children[0]
		row.Role = "work"
		if e.Calendar != "local" || e.SourceMessage != 0 || e.InviteUID != "" {
			row.Role = "mail"
		}
		project := idx.project(e)
		row.Tint, row.Caption = project.MeetingColor, project.Name
		if doc.deskLive || doc.pwaLive {
			if err := s.todayTransfer(&row, e, idx); err != nil {
				return err
			}
		}
		if e.AllDay {
			row.Style = "all-day"
		}
		schedule.Children = append(schedule.Children, row)
	}
	slices.SortStableFunc(schedule.Children, func(a, b Component) int {
		clock := func(c Component) string {
			if c.Style == "all-day" {
				return ""
			}
			return strings.SplitN(c.Text, "–", 2)[0]
		}
		return strings.Compare(clock(a), clock(b))
	})
	return nil
}
