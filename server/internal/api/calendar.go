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

func (s *Server) buildCalendar(doc *Document, screen string, desk bool) error {
	doc.Active, doc.Layout, doc.Heading = calendarScreen, "read", "Календарь"
	if !desk {
		doc.Tabs = []Filter{{ID: calendarScreen, Title: "Неделя"},
			{ID: "calendar:month", Title: "Месяц"}}
	}
	part, value, _ := strings.Cut(screen, "~")
	// Основная HTML-оболочка сохраняет адрес во время перехода. Полный
	// календарный документ браузер получает с отдельной проверкой владельца.
	if !desk {
		if part == "calendar:event" && strings.HasPrefix(value, "ews-") {
			return nil
		}
		switch part {
		case "calendar:colors", "calendar:hours", "calendar:agenda", "calendar:three", "calendar:work",
			"calendar:seven", "calendar:day", "calendar:year":
			return nil
		}
	}
	doc.ActiveTab = calendarScreen
	switch part {
	case "calendar:links", "calendar:shift":
		if !doc.deskLive {
			return store.ErrCalendarRevision
		}
		if part == "calendar:links" {
			return s.meetingLinkForm(doc, value)
		}
		return s.shiftForm(doc, value)
	case "calendar:colors":
		if !doc.deskLive {
			return fmt.Errorf("цвета встреч доступны в приложении на Mac")
		}
		s.deskColorForm(doc, value)
		return nil
	case "calendar:hours":
		if !doc.deskLive {
			return fmt.Errorf("рабочие часы доступны в приложении на Mac")
		}
		s.deskHoursForm(doc, value)
		return nil
	case "calendar:google":
		doc.Heading = "Подключённые календари"
		doc.Components = append(doc.Components, backCrumb(calendarScreen, "Календарь", "Подключённые календари"))
		for _, account := range s.eng.Accounts() {
			row := Component{Type: "row", Subtitle: account.Username,
				Actions: []Action{calendarLink(entityAddr(mailScreen, account.Name, mailTabSync), "Синхронизация")}}
			if doc.deskLive && s.eng.MailConf(account.Name).Auth == store.AuthEWS {
				row.Subtitle = account.Name
				row.Caption = "Exchange · основной календарь · только чтение"
				row.Actions = append([]Action{calendarLink(calendarScreen, "Открыть календарь")}, row.Actions...)
			}
			doc.Components = append(doc.Components, row)
		}
		if len(s.eng.Accounts()) == 0 {
			empty := emptyState("Календарей нет", "Календарь приходит вместе с ящиком: Google — через вход OAuth на экране ящика.", "calendar")
			empty.Actions = []Action{{Action: "$goto", Target: mailScreen, Label: "Ящики", Style: "primary"}}
			doc.Components = append(doc.Components, empty)
		}
		return nil
	case "calendar:new", "calendar:from-mail", "calendar:event":
		if doc.deskLive && part == "calendar:event" && strings.HasPrefix(value, "ews-") {
			s.deskAppointment(doc, value)
			e, _ := s.cachedAppointment(value)
			return s.attachMeetingLinks(doc, e)
		}
		// Веб-календарь передаёт день, Desk также поддерживает выбор часа.
		if !desk && part == "calendar:new" && len(value) == len(time.DateOnly) && value != time.Now().Format(time.DateOnly) {
			value += "T09:00"
		}
		event, err := s.initialCalendarEvent(part, value)
		if err != nil {
			return err
		}
		s.calendarForm(doc, event)
		if event.Revision > 0 {
			return s.attachMeetingLinks(doc, event)
		}
		return nil
	case "calendar:agenda":
		if !doc.deskLive {
			return fmt.Errorf("неизвестный экран календаря")
		}
		return s.calendarRange(doc, part, value, desk)
	case "calendar:three", "calendar:work", "calendar:seven":
		if !doc.deskLive {
			return fmt.Errorf("неизвестный экран календаря")
		}
		fallthrough
	case "calendar:day", "calendar:year":
		if !desk {
			return fmt.Errorf("неизвестный экран календаря")
		}
		fallthrough
	case calendarScreen, "calendar:week", "calendar:month":
		if part == "calendar:three" {
			part = "calendar:day"
		} // Закладки до 1.0.29.
		if doc.deskLive {
			doc.Tabs = []Filter{{ID: "calendar:day", Title: "День"}, {ID: "calendar:work", Title: "Рабочая неделя"}, {ID: "calendar:seven", Title: "Неделя"}, {ID: "calendar:month", Title: "Месяц"}, {ID: "calendar:year", Title: "Год"}}
		} else if desk {
			doc.Tabs = []Filter{{ID: "calendar:day", Title: "День"}, {ID: "calendar:week", Title: "Неделя"}, {ID: "calendar:month", Title: "Месяц"}, {ID: "calendar:year", Title: "Год"}}
		}
		return s.calendarRange(doc, part, value, desk)
	default:
		return fmt.Errorf("неизвестный экран календаря")
	}
}

func (s *Server) calendarTime() time.Time {
	if s.calendarNow != nil {
		return s.calendarNow()
	}
	return time.Now()
}

func (s *Server) calendarRange(doc *Document, part, value string, desk bool) error {
	now := s.calendarTime()
	from := now.In(time.Local)
	if value != "" {
		var err error
		from, err = time.ParseInLocation(time.DateOnly, value, time.Local)
		if err != nil {
			return err
		}
	}
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	chosen := from.Format(time.DateOnly)
	var to, previous time.Time
	switch part {
	case "calendar:agenda":
		from, to = meetingPeriod(now, from)
	case "calendar:day":
		previous, to = from.AddDate(0, 0, -1), from.AddDate(0, 0, 1)
	case "calendar:year":
		from = time.Date(from.Year(), time.January, 1, 0, 0, 0, 0, from.Location())
		previous, to = from.AddDate(-1, 0, 0), from.AddDate(1, 0, 0)
	case "calendar:month":
		doc.ActiveTab = "calendar:month"
		from = from.AddDate(0, 0, 1-from.Day())
		previous, to = from.AddDate(0, -1, 0), from.AddDate(0, 1, 0)
	default:
		if part != "calendar:work" && part != "calendar:seven" {
			part = "calendar:week"
		}
		from = from.AddDate(0, 0, -(int(from.Weekday())+6)%7)
		previous, to = from.AddDate(0, 0, -7), from.AddDate(0, 0, 7)
	}
	if !desk {
		chosen = from.Format(time.DateOnly)
	} else {
		doc.ActiveTab = part
	}
	workweek := part == "calendar:work" || (doc.deskLive && part == "calendar:week" && s.eng.Store().Setting(deskWeekdaysKey, "false") == "true")
	if doc.deskLive && part == "calendar:week" {
		doc.ActiveTab = "calendar:seven"
		if workweek {
			doc.ActiveTab = "calendar:work"
		}
	}
	if desk && value != "" {
		// При смене масштаба остаёмся на выбранной дате.
		for i := range doc.Tabs {
			if doc.Tabs[i].ID == doc.ActiveTab {
				doc.ActiveTab += "~" + chosen
			}
			doc.Tabs[i].ID += "~" + chosen
		}
	}
	doc.Subheading = periodText(from, to.AddDate(0, 0, -1))
	// в шапке одно действие; второстепенное — в «···» (ux-audit-fixes 8.3:
	// на телефоне три кнопки шапки съедали первый экран)
	doc.ToolbarActions = []Action{calendarLink("calendar:new~"+chosen, "Создать событие")}
	doc.ToolbarActions[0].Style = "primary"
	doc.ToolbarMenu = append(doc.ToolbarMenu, calendarLink("calendar:google", "Подключённые календари"))
	if collections, err := s.googleCalendarCollections(); err == nil && len(collections) > 0 {
		doc.ToolbarMenu = append(doc.ToolbarMenu, Action{Action: "calendar_google_refresh", Label: "Обновить события Google"})
	}
	span := "Неделя"
	switch part {
	case "calendar:day":
		span, doc.Subheading = "День", dayTitle(from)
	case "calendar:work":
		span = "Рабочая неделя"
	case "calendar:month":
		span = "Месяц"
	case "calendar:year":
		span, doc.Subheading = "Год", strconv.Itoa(from.Year())
	}
	navigation := Component{Type: "button", Actions: []Action{
		calendarLink(part+"~"+previous.Format(time.DateOnly), "‹ "+span+" назад"),
		calendarLink(part, "Сегодня"),
		calendarLink(part+"~"+to.Format(time.DateOnly), span+" вперёд ›"),
	}}
	items, err := s.eng.Store().CalendarEvents(from, to)
	if err != nil {
		return err
	}
	selected := map[string]bool{"local": true}
	calendars, calendarErr := s.googleCalendarCollections()
	if calendarErr == nil {
		for _, col := range calendars {
			selected[col.Key()] = true
		}
	}
	visible := items[:0]
	for _, event := range items {
		if selected[event.Calendar] {
			visible = append(visible, event)
		}
	}
	if desk {
		if doc.deskLive {
			visible = s.deskExchange(doc, from, to, visible, &navigation)
		}
		if part == "calendar:agenda" {
			doc.Tabs = nil
			doc.Components = []Component{deskAgenda(from, to, visible)}
			return nil
		}
		navigation.Style = "calendar-nav"
		if doc.deskLive {
			s.deskPlanner(&navigation, part, chosen, from, to, now, visible, calendars)
			if part == "calendar:year" {
				navigation.Title = strconv.Itoa(from.Year())
			}
			doc.ToolbarMenu = append([]Action{calendarLink("calendar:hours~"+part+"~"+chosen, "Рабочая неделя и часы"), calendarLink("calendar:colors~"+part+"~"+chosen, "Цвета встреч")}, doc.ToolbarMenu...)
		}
		doc.Components = append(doc.Components, navigation)
		if part == "calendar:year" {
			year := calendarYear(from, now, visible)
			if doc.deskLive && s.eng.Store().Setting(productionKey, "true") == "true" {
				markProductionDays(&year, from.Year())
			}
			doc.Components = append(doc.Components, year)
			return nil
		}
		if part != "calendar:month" {
			// Only the time grid is shorter. Keep the agenda, data range and navigation on a full week.
			gridEnd := to
			if workweek {
				gridEnd = from.AddDate(0, 0, 5)
			}
			hours := calendarHours(from, gridEnd, now, visible, chosen)
			hours.Meta = s.workHours()
			doc.Components = append(doc.Components, hours)
			return nil
		} else {
			grid := calendarGrid(from, to, now, visible, true)
			for i := range grid.Children {
				day := &grid.Children[i]
				if day.ID == "" {
					continue
				}
				if day.ID == chosen && value != "" {
					day.Level = "selected"
				}
			}
			doc.Components = append(doc.Components, grid)
		}
	} else {
		doc.Components = append(doc.Components, calendarGrid(from, to, now, visible, part == "calendar:month"), navigation)
	}
	if len(visible) == 0 {
		doc.Components = append(doc.Components, emptyState("В этом периоде нет событий",
			"Здесь события, созданные в Сёме, и события подключённых календарей. Новое — «Создать событие» в шапке.", "calendar"))
	}
	// события по дням: строка «понедельник, 7 декабря», под ней время —
	// сплошной список с датой в каждой строке читался как журнал, а не
	// календарь
	day := ""
	for _, event := range visible {
		start := eventDay(event)
		if d := start.Format(time.DateOnly); d != day {
			day = d
			doc.Components = append(doc.Components, Component{Type: "text", Style: "day", Text: dayTitle(start)})
		}
		when := eventSpan(event)
		place := event.Place
		if event.RemoteID != "" {
			place = strings.TrimSpace(place + " · Google")
		} else if strings.HasPrefix(event.Calendar, "ews:") {
			place = strings.Trim(strings.TrimSpace(place+" · Exchange"), " ·")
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
	start := s.calendarTime().In(zone).Truncate(time.Hour).Add(time.Hour)
	if strings.Contains(value, "T") {
		at, err := time.ParseInLocation("2006-01-02T15:04", value, zone)
		if err != nil || at.Format("2006-01-02T15:04") != value {
			return event, fmt.Errorf("проверьте время начала события")
		}
		start = at
	} else if value != "" && value != start.Format(time.DateOnly) {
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
	doc.ToolbarActions = nil
	if event.Revision > 0 {
		doc.Heading = event.Title
	}
	doc.Components = append(doc.Components, backCrumb(calendarScreen, "Календарь", doc.Heading))
	if event.ReservationKey != "" {
		doc.Components = append(doc.Components, Component{Type: "row",
			Subtitle: "Техническая запись управляется исходной встречей", Caption: dayTitle(eventDay(event)) + " · " + eventSpan(event)})
		return
	}
	if doc.deskLive && event.Revision > 0 {
		addMeetingLinks(doc, event.Place, event.Notes, nil)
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
			doc.Components = append(doc.Components, Component{Type: "text", Style: "callout", Title: "Только чтение.",
				Text: "Этот календарь Google не даёт Сёме менять события: правится он в самом Google."},
				Component{Type: "row", Subtitle: event.Title, Detail: event.Notes,
					Caption: dayTitle(eventDay(event)) + " · " + eventSpan(event), Expanded: true, Expandable: true})
			return
		}
		doc.Subheading = col.Title
	}
	if event.RecurringID != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Style: "callout", Title: "Повторяющееся событие.",
			Text: "Правки относятся только к этому повторению, остальные не меняются."})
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
			Field{Type: "toggle", Name: "all_day", Label: "Весь день", Value: strconv.FormatBool(event.AllDay)},
			Field{Type: "text", Name: "place", Label: "Место или ссылка", Value: event.Place},
			// описание пишут люди — обычным шрифтом, а не редактором кода
			Field{Type: "textarea", Name: "notes", Label: "Описание", Value: event.Notes},
			// редкое — под «Ещё N полей», пока не заполнено
			Field{Type: "text", Name: "attendees", Label: "Участники", Value: strings.Join(event.Attendees, ", "),
				Hint: "Адреса через запятую", More: len(event.Attendees) == 0},
			Field{Type: "toggle", Name: "notify", Label: "Отправить уведомления участникам", More: len(event.Attendees) == 0},
			Field{Type: "number", Name: "reminder", Label: "Напомнить за", Unit: "мин", Value: reminder,
				Hint: "Пусто — как в настройках календаря", Min: 0, Max: 40320, More: reminder == ""},
			Field{Type: "text", Name: "zone", Label: "Часовой пояс", Value: event.Zone,
				// прятать можно только настоящий пояс: безымянный «Local» форма не
				// примет, и человек должен видеть поле, которое ей не понравилось
				Hint: "Имя пояса, например Europe/Moscow", More: event.Zone != "" && event.Zone != "Local" && event.Zone == time.Local.String()}),
		Submit: &Action{Action: "calendar_save", Target: target, Label: "Сохранить", Style: "primary"}})
	if event.Revision > 0 {
		confirm := "Удалить это событие из календаря?"
		if len(event.Attendees) > 0 && event.RemoteID != "" {
			confirm = "Удалить событие и отправить отмену участникам?"
		}
		// разрушительное — в «···» шапки (ux-audit-fixes 8.2)
		doc.ToolbarMenu = append(doc.ToolbarMenu, Action{
			Action: "calendar_delete", Target: target, Label: "Удалить событие…", Style: "destructive",
			Confirm: confirm, ConfirmOK: "Удалить",
		})
	}
}

func (s *Server) deleteCalendarEvent(req actionRequest, event calendar.Event) error {
	if event.ReservationKey != "" {
		return fmt.Errorf("техническая запись управляется исходной встречей")
	}
	change, err := s.meetingChange(event, event, true, nil)
	if err != nil {
		return err
	}
	if event.RemoteID != "" {
		col, err := s.googleCalendarCollection(event.Calendar)
		if err != nil {
			return err
		}
		if browserCalendarAction(req) && (!col.Writable || s.eng.MailboxReadOnly(col.Account)) {
			return fmt.Errorf("календарь доступен только для чтения")
		}
		provider, err := s.googleCalendar(col.Account)
		if err != nil {
			return err
		}
		if err := provider.Remove(req.ctx, col, event, len(event.Attendees) > 0); err != nil {
			return err
		}
	}
	if err := s.eng.Store().DeleteCalendarEventWithTasks(event.ID, event.Revision, change, s.agendaSourceUpdate(event, true)...); err != nil {
		return err
	}
	s.eng.CloseNotification("calendar:"+event.ID, store.NotifyDone, "календарь")
	return nil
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
	if event.ReservationKey != "" {
		return "", fmt.Errorf("техническая запись управляется исходной встречей")
	}
	if event.Revision != revision {
		return "", store.ErrCalendarRevision
	}
	if req.Action == "calendar_delete" {
		if err := s.deleteCalendarEvent(req, event); err != nil {
			return "", err
		}
		return calendarScreen, nil
	}
	original := event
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
	var change *store.MeetingChange
	if revision > 0 {
		change, err = s.meetingChange(original, event, false, req.Params)
		if err != nil {
			return "", err
		}
	}
	if strings.HasPrefix(event.Calendar, "google:") {
		if (hasGuests || len(event.Attendees) > 0) && !notify {
			return "", fmt.Errorf("подтвердите отправку уведомлений участникам")
		}
		col, err := s.googleCalendarCollection(event.Calendar)
		if err != nil {
			return "", err
		}
		if browserCalendarAction(req) && (!col.Writable || s.eng.MailboxReadOnly(col.Account)) {
			return "", fmt.Errorf("календарь доступен только для чтения")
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
	if err := s.eng.Store().SaveCalendarEventWithTasks(event, change, s.agendaSourceUpdate(event, false)...); err != nil {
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

var ruWeekdayName = [...]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}

// dayTitle — «понедельник, 7 декабря» (год — только не текущий).
func dayTitle(t time.Time) string {
	return ruWeekdayName[t.Weekday()] + ", " + ruDateShort(t)
}

// periodText — «1 — 7 декабря», «28 ноября — 4 декабря», «1 — 31 декабря 2027».
func periodText(from, last time.Time) string {
	if from.Month() == last.Month() && from.Year() == last.Year() {
		return fmt.Sprintf("%d — %s", from.Day(), ruDateShort(last))
	}
	return ruDateShort(from) + " — " + ruDateShort(last)
}

// eventSpan — время события внутри его дня: «10:00 — 11:30», «весь день»;
// событие на несколько дней называет и день конца.
func eventSpan(event calendar.Event) string {
	if event.AllDay {
		end, err := time.Parse(time.DateOnly, event.EndDate)
		if err == nil && end.AddDate(0, 0, -1).Format(time.DateOnly) != event.StartDate {
			return "весь день · до " + ruDateShort(end.AddDate(0, 0, -1))
		}
		return "весь день"
	}
	start, end := event.Start.In(time.Local), event.End.In(time.Local)
	out := start.Format("15:04") + " — " + end.Format("15:04")
	if start.Format(time.DateOnly) != end.Format(time.DateOnly) {
		out = start.Format("15:04") + " — " + ruDateShort(end) + " " + end.Format("15:04")
	}
	return out
}

// eventDay — день начала события в местном времени; у события на весь день
// времени нет, есть только дата.
func eventDay(event calendar.Event) time.Time {
	if event.AllDay {
		day, _ := time.ParseInLocation(time.DateOnly, event.StartDate, time.Local)
		return day
	}
	return event.Start.In(time.Local)
}
