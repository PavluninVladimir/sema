package api

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const calendarScreen = "calendar"

func isCalendarScreen(screen string) bool {
	return screen == calendarScreen || strings.HasPrefix(screen, calendarScreen+":")
}

func calendarLink(target, label string) Action {
	return Action{Action: "$goto", Target: target, Label: label}
}

func (s *Server) buildCalendar(doc *Document, screen string) error {
	doc.Active, doc.Layout, doc.Heading = calendarScreen, "read", "Календарь"
	doc.Tabs = []Filter{{ID: calendarScreen, Title: "Неделя"},
		{ID: "calendar:month", Title: "Месяц"}}
	part, value, _ := strings.Cut(screen, "~")
	doc.ActiveTab = calendarScreen
	switch part {
	case "calendar:google":
		doc.Heading = "Подключённые календари"
		for _, account := range s.eng.Accounts() {
			doc.Components = append(doc.Components, Component{Type: "row", Subtitle: account.Username,
				Actions: []Action{calendarLink(entityAddr(mailScreen, account.Name, mailTabSync), "Синхронизация")}})
		}
		return nil
	case "calendar:new", "calendar:from-mail", "calendar:event":
		event, err := s.initialCalendarEvent(part, value)
		if err != nil {
			return err
		}
		s.calendarForm(doc, event)
		return nil
	case calendarScreen, "calendar:week", "calendar:month":
		return s.calendarRange(doc, part, value)
	default:
		return fmt.Errorf("неизвестный экран календаря")
	}
}

func (s *Server) calendarRange(doc *Document, part, value string) error {
	from := time.Now().In(time.Local)
	if value != "" {
		var err error
		from, err = time.ParseInLocation(time.DateOnly, value, time.Local)
		if err != nil {
			return err
		}
	}
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	var to, previous time.Time
	if part == "calendar:month" {
		doc.ActiveTab = "calendar:month"
		from = from.AddDate(0, 0, 1-from.Day())
		previous, to = from.AddDate(0, -1, 0), from.AddDate(0, 1, 0)
	} else {
		part = "calendar:week"
		from = from.AddDate(0, 0, -(int(from.Weekday())+6)%7)
		previous, to = from.AddDate(0, 0, -7), from.AddDate(0, 0, 7)
	}
	doc.Subheading = from.Format("02.01.2006") + " — " + to.AddDate(0, 0, -1).Format("02.01.2006")
	doc.ToolbarActions = []Action{calendarLink("calendar:new~"+from.Format(time.DateOnly), "Создать событие")}
	doc.ToolbarActions[0].Style = "primary"
	doc.ToolbarActions = append(doc.ToolbarActions, calendarLink("calendar:google", "Подключённые календари"))
	if collections, err := s.googleCalendarCollections(); err == nil && len(collections) > 0 {
		doc.ToolbarActions = append(doc.ToolbarActions, Action{Action: "calendar_google_refresh", Label: "Обновить события Google"})
	}
	doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
		calendarLink(part+"~"+previous.Format(time.DateOnly), "‹ Предыдущий период"),
		calendarLink(part, "Сегодня"),
		calendarLink(part+"~"+to.Format(time.DateOnly), "Следующий период ›"),
	}})
	items, err := s.eng.Store().CalendarEvents(from, to)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		doc.Components = append(doc.Components, emptyState("В этом периоде нет событий", "", "calendar"))
	}
	selected := map[string]bool{"local": true}
	if calendars, err := s.googleCalendarCollections(); err == nil {
		for _, col := range calendars {
			selected[col.Key()] = true
		}
	}
	for _, event := range items {
		if !selected[event.Calendar] {
			continue
		}
		when := event.Start.In(time.Local).Format("02.01 · 15:04") + " — " + event.End.In(time.Local).Format("02.01 · 15:04")
		if event.AllDay {
			end, _ := time.Parse(time.DateOnly, event.EndDate)
			when = event.StartDate + " — " + end.AddDate(0, 0, -1).Format(time.DateOnly) + " · Весь день"
		}
		place := event.Place
		if event.RemoteID != "" {
			place = strings.TrimSpace(place + " · Google")
		}
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: event.Title,
			Caption: place, Meta: when, Actions: []Action{calendarLink("calendar:event~"+event.ID, "Открыть")}})
	}
	return nil
}

func (s *Server) initialCalendarEvent(part, value string) (calendar.Event, error) {
	event := calendar.Event{ID: rand.Text(), Calendar: "local", Zone: time.Local.String()}
	if _, err := time.LoadLocation(event.Zone); err != nil || event.Zone == "Local" {
		event.Zone = "UTC"
	}
	if part == "calendar:event" {
		return s.eng.Store().CalendarEvent(value)
	}
	if part == "calendar:from-mail" {
		source, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return event, err
		}
		message, err := s.eng.Store().Message(source)
		if err != nil {
			return event, err
		}
		event.SourceMessage, event.Title = source, message.Subject
		return s.calendarFromInvitation(event)
	}
	zone, _ := time.LoadLocation(event.Zone)
	start := time.Now().In(zone).Truncate(time.Hour).Add(time.Hour)
	if value != "" && value != start.Format(time.DateOnly) {
		day, err := time.ParseInLocation(time.DateOnly, value, zone)
		if err != nil {
			return event, err
		}
		start = time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, zone)
	}
	event.Start, event.End = start, start.Add(time.Hour)
	return event, nil
}

func (s *Server) calendarForm(doc *Document, event calendar.Event) {
	doc.Heading = "Новое событие"
	doc.ToolbarActions = []Action{calendarLink(calendarScreen, "Календарь")}
	if event.Revision > 0 {
		doc.Heading = event.Title
	}
	if event.SourceMessage > 0 {
		doc.ToolbarActions = append(doc.ToolbarActions,
			calendarLink("msg:"+strconv.FormatInt(event.SourceMessage, 10), "Исходное письмо"))
	}
	zone, err := time.LoadLocation(event.Zone)
	if err != nil {
		zone = time.UTC
	}
	startDate, endDate, startTime, endTime := event.StartDate, event.EndDate, "", ""
	if event.AllDay {
		end, err := time.Parse(time.DateOnly, event.EndDate)
		if err == nil {
			endDate = end.AddDate(0, 0, -1).Format(time.DateOnly)
		}
	} else if !event.Start.IsZero() {
		start, end := event.Start.In(zone), event.End.In(zone)
		startDate, endDate = start.Format(time.DateOnly), end.Format(time.DateOnly)
		startTime, endTime = start.Format(calendar.ClockFormat), end.Format(calendar.ClockFormat)
	}
	reminder := ""
	if event.ReminderMinutes != nil {
		reminder = strconv.Itoa(*event.ReminderMinutes)
	}
	target := event.ID + "." + strconv.FormatInt(event.Revision, 10)
	options, selected := s.calendarChoices(event.Calendar)
	if event.RemoteID != "" {
		col, err := s.googleCalendarCollection(event.Calendar)
		if err != nil || !col.Writable {
			doc.Components = append(doc.Components, Component{Type: "text", Text: "Календарь доступен только для чтения"},
				Component{Type: "row", Subtitle: event.Title, Detail: event.Notes,
					Caption: startDate + " " + startTime + " — " + endDate + " " + endTime, Expanded: true, Expandable: true})
			return
		}
		doc.Subheading = col.Title
	}
	if event.RecurringID != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: "Правки относятся к этому повторяющемуся событию"})
	}
	fields := []Field{}
	if event.Revision == 0 {
		fields = append(fields, Field{Type: "picker", Name: "collection", Label: "Календарь", Value: selected, Options: options})
	}
	doc.Components = append(doc.Components, Component{Type: "form", ID: "calendar-event",
		Fields: append(fields,
			Field{Type: "text", Name: "title", Label: "Название", Value: event.Title},
			Field{Type: "date", Name: "start_date", Label: "Начало", Value: startDate},
			Field{Type: "time", Name: "start_time", Label: "Время начала", Value: startTime},
			Field{Type: "date", Name: "end_date", Label: "Последний день", Value: endDate},
			Field{Type: "time", Name: "end_time", Label: "Время окончания", Value: endTime},
			Field{Type: "text", Name: "zone", Label: "Часовой пояс", Value: event.Zone, Hint: "Например, Europe/Samara"},
			Field{Type: "toggle", Name: "all_day", Label: "Весь день", Value: strconv.FormatBool(event.AllDay)},
			Field{Type: "text", Name: "place", Label: "Место или ссылка", Value: event.Place},
			Field{Type: "number", Name: "reminder", Label: "Напомнить за, минут", Value: reminder,
				Hint: "Пустое значение использует обычные настройки календаря", Min: 0, Max: 40320},
			Field{Type: "code", Name: "notes", Label: "Описание", Value: event.Notes},
			Field{Type: "text", Name: "attendees", Label: "Участники", Value: strings.Join(event.Attendees, ", "), Hint: "Адреса через запятую"},
			Field{Type: "toggle", Name: "notify", Label: "Отправить уведомления участникам"}),
		Submit: &Action{Action: "calendar_save", Target: target, Label: "Сохранить", Style: "primary"}})
	if event.Revision > 0 {
		confirm := "Удалить это событие из календаря?"
		if len(event.Attendees) > 0 && event.RemoteID != "" {
			confirm = "Удалить событие и отправить отмену участникам?"
		}
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{{
			Action: "calendar_delete", Target: target, Label: "Удалить", Style: "destructive", Confirm: confirm,
		}}})
	}
}

func (s *Server) calendarActions(req actionRequest) (string, error) {
	if strings.HasPrefix(req.Action, "calendar_google_") {
		return s.googleCalendarActions(req)
	}
	if req.Action != "calendar_save" && req.Action != "calendar_delete" {
		return "", errUnhandled
	}
	id, rev, _ := strings.Cut(req.Target, ".")
	revision, err := strconv.ParseInt(rev, 10, 64)
	if err != nil || revision < 0 || len(id) != 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", fmt.Errorf("некорректная версия события")
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	var event calendar.Event
	if revision == 0 {
		if _, lookupErr := s.eng.Store().CalendarEvent(id); lookupErr == nil {
			return "calendar:event~" + id, nil
		} else if !errors.Is(lookupErr, sql.ErrNoRows) {
			return "", lookupErr
		}
		part, value, _ := strings.Cut(req.Screen, "~")
		event, err = s.initialCalendarEvent(part, value)
		event.ID = id
	} else {
		event, err = s.eng.Store().CalendarEvent(id)
		if err == nil && strings.HasPrefix(req.Screen, "calendar:from-mail~") {
			part, value, _ := strings.Cut(req.Screen, "~")
			imported, loadErr := s.initialCalendarEvent(part, value)
			if loadErr == nil && imported.ID == event.ID {
				event.SourceMessage, event.InviteSequence = imported.SourceMessage, imported.InviteSequence
			}
		}
	}
	if err != nil {
		return "", err
	}
	if event.Revision != revision {
		return "", store.ErrCalendarRevision
	}
	if req.Action == "calendar_delete" {
		if event.RemoteID != "" {
			col, err := s.googleCalendarCollection(event.Calendar)
			if err != nil {
				return "", err
			}
			provider, err := s.googleCalendar(col.Account)
			if err != nil {
				return "", err
			}
			if err := provider.Remove(req.ctx, col, event, len(event.Attendees) > 0); err != nil {
				return "", err
			}
		}
		if err := s.eng.Store().DeleteCalendarEvent(id, revision); err != nil {
			return "", err
		}
		s.eng.CloseNotification("calendar:"+id, store.NotifyDone, "календарь")
		return calendarScreen, nil
	}
	if revision == 0 && req.Params["collection"] != "" {
		event.Calendar, err = s.calendarChoice(req.Params["collection"])
		if err != nil {
			return "", err
		}
	}
	notify := req.Params["notify"] == "true"
	hasGuests := len(event.Attendees) > 0
	event.Attendees = nil
	if field := strings.TrimSpace(req.Params["attendees"]); field != "" {
		addresses, err := mail.ParseAddressList(field)
		if err != nil || len(addresses) > 100 {
			return "", fmt.Errorf("проверьте адреса участников")
		}
		for _, address := range addresses {
			event.Attendees = append(event.Attendees, address.Address)
		}
	}
	event.ReminderMinutes = nil
	if value := strings.TrimSpace(req.Params["reminder"]); value != "" {
		minutes, err := strconv.Atoi(value)
		if err != nil || minutes < 0 || minutes > 40320 {
			return "", fmt.Errorf("укажите число минут до события от 0 до 40320")
		}
		event.ReminderMinutes = &minutes
	}
	event.Title, event.Notes, event.Place = strings.TrimSpace(req.Params["title"]), req.Params["notes"], req.Params["place"]
	event.Zone, event.AllDay = strings.TrimSpace(req.Params["zone"]), req.Params["all_day"] == "true"
	if event.Title == "" || len(event.Title) > 500 || len(event.Notes) > 32<<10 || len(event.Place) > 2048 {
		return "", fmt.Errorf("заполните название и проверьте длину полей")
	}
	if err := event.ValidateTime(req.Params["start_date"], req.Params["start_time"],
		req.Params["end_date"], req.Params["end_time"]); err != nil {
		return "", err
	}
	if strings.HasPrefix(event.Calendar, "google:") {
		if (hasGuests || len(event.Attendees) > 0) && !notify {
			return "", fmt.Errorf("подтвердите отправку уведомлений участникам")
		}
		col, err := s.googleCalendarCollection(event.Calendar)
		if err != nil {
			return "", err
		}
		provider, err := s.googleCalendar(col.Account)
		if err != nil {
			return "", err
		}
		event, err = provider.Write(req.ctx, col, event, notify)
		if err != nil {
			return "", err
		}
	}
	if err := s.eng.Store().SaveCalendarEvent(event); err != nil {
		return "", err
	}
	if event.RemoteID == "" {
		s.saveCalendarReminder(event)
	}
	return "calendar:event~" + id, nil
}

func (s *Server) saveCalendarReminder(event calendar.Event) {
	key := "calendar:" + event.ID
	if event.ReminderMinutes == nil {
		s.eng.CloseNotification(key, store.NotifyDone, "календарь")
		return
	}
	start := event.Start
	if event.AllDay {
		location, err := time.LoadLocation(event.Zone)
		if err != nil {
			location = time.UTC
		}
		day, _ := time.ParseInLocation(time.DateOnly, event.StartDate, location)
		start = time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, location)
	}
	if start.Before(time.Now()) {
		s.eng.CloseNotification(key, store.NotifyDone, "календарь")
		return
	}
	due := start.UTC().Format(time.RFC3339)
	remind := start.Add(-time.Duration(*event.ReminderMinutes) * time.Minute).UTC().Format(time.RFC3339)
	_, _ = s.eng.Store().PutNotification(&store.Notification{
		Key: key, Source: "core", Title: event.Title, Summary: event.Place,
		Level: "ok", Due: due, RemindAt: remind, Ref: "calendar:event~" + event.ID,
	})
}

const localCalendarLabel = "Календарь Сёмы"

func calendarChoiceName(col calendar.Collection) string {
	return fmt.Sprintf("%s · %s · %s", col.Title, col.Account, col.ID)
}

func (s *Server) calendarChoices(selected string) ([]string, string) {
	items, _ := s.googleCalendarCollections()
	options := []string{localCalendarLabel}
	choice := localCalendarLabel
	for _, col := range items {
		if col.Writable {
			label := calendarChoiceName(col)
			options = append(options, label)
			if col.Key() == selected {
				choice = label
			}
		}
	}
	return options, choice
}

func (s *Server) calendarChoice(label string) (string, error) {
	if label == localCalendarLabel {
		return "local", nil
	}
	items, err := s.googleCalendarCollections()
	if err != nil {
		return "", err
	}
	for _, col := range items {
		if col.Writable && calendarChoiceName(col) == label {
			return col.Key(), nil
		}
	}
	return "", fmt.Errorf("календарь недоступен для записи")
}
