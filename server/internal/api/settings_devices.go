package api

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const devicesScreen = "settings:devices"

var (
	mailCopyOptions = []string{"headers", "body", "attachments"}
	mailCopyLabels  = []string{"Заголовки писем", "Текст писем", "Вложения"}
)

func (s *Server) buildDevices(doc *Document) error {
	doc.Heading = sectionTitle[devicesScreen]
	doc.Layout = "wide"
	st := s.eng.Store()
	choices, err := st.SourceExecutors()
	if err != nil {
		return err
	}
	keys := []string{"local", "server"}
	var devices []string
	for key := range choices {
		if key != "local" && key != "server" {
			devices = append(devices, key)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		a, b := choices[devices[i]], choices[devices[j]]
		if a == b {
			return devices[i] < devices[j]
		}
		return a < b
	})
	keys = append(keys, devices...)
	section := Component{Type: "section", Title: "Устройства"}
	for _, key := range keys {
		section.Children = append(section.Children, Component{Type: "row", Subtitle: choices[key]})
	}
	doc.Components = append(doc.Components, section, Component{Type: "text", Style: "secondary",
		Text: "Здесь можно сохранить назначение и правила обмена. Копии и запросы между устройствами пока недоступны."})

	accounts := s.eng.Accounts()
	for _, account := range accounts {
		conf := s.eng.MailConf(account.Name)
		mailStatus := "Успешный вход ещё не зафиксирован"
		if conf.Connected != "" {
			mailStatus = "Последний успешный вход " + whenText(conf.Connected)
		}
		mail, err := s.sourceRouteForm("mail", account.Name, "Почта", keys, choices, mailStatus)
		if err != nil {
			return err
		}
		block := Component{Type: "section", Title: account.Username, Children: []Component{mail}}
		if supportsGoogleCalendar(conf) || conf.Auth == store.AuthEWS {
			calendarStatus, err := s.sourceCalendarStatus(account.Name)
			if err != nil {
				return err
			}
			cal, err := s.sourceRouteForm("calendar", account.Name, "Календарь", keys, choices, calendarStatus)
			if err != nil {
				return err
			}
			block.Children = append(block.Children, cal)
		}
		doc.Components = append(doc.Components, block)
	}
	if len(accounts) == 0 {
		doc.Components = append(doc.Components, Component{Type: "text", Text: "Подключите почтовый ящик, чтобы настроить загрузку.", Actions: []Action{
			{Action: "$goto", Target: entityAddr(mailScreen, mailNew, ""), Label: "Добавить ящик"},
		}})
	}
	return nil
}

func (s *Server) sourceCalendarStatus(account string) (string, error) {
	st := s.eng.Store()
	collections, err := st.CalendarCollections(account)
	if err != nil {
		return "", err
	}
	var lastFull time.Time
	for _, collection := range collections {
		_, at, err := st.CalendarCursor(collection.Key())
		if err != nil {
			return "", err
		}
		if at.After(lastFull) {
			lastFull = at
		}
	}
	if lastFull.IsZero() {
		return "Полная загрузка календаря ещё не зафиксирована", nil
	}
	return "Последняя полная загрузка календаря " + lastFull.Local().Format("02.01.2006 15:04"), nil
}

func (s *Server) sourceRouteForm(kind, id, title string, keys []string, choices map[string]string, status string) (Component, error) {
	st := s.eng.Store()
	route, err := st.SourceRoute(kind, id)
	if err != nil {
		return Component{}, err
	}
	runsHere, err := st.CanRunSource(kind, id)
	if err != nil {
		return Component{}, err
	}
	options := make([]string, 0, len(keys)+1)
	labels := make([]string, 0, len(keys)+1)
	for _, key := range keys {
		options = append(options, key)
		labels = append(labels, choices[key])
	}
	state := "Загрузка назначена этому экземпляру Сёмы"
	switch {
	case choices[route.Executor] == "":
		options = append(options, route.Executor)
		labels = append(labels, "Ранее назначенное устройство недоступно")
		state = "Назначенное устройство недоступно"
	case !runsHere:
		state = "Ожидает загрузки на устройстве «" + choices[route.Executor] + "»"
	}
	fields := []Field{
		{Type: "picker", Name: "executor", Label: "Где загружать", Value: route.Executor, Options: options, OptionLabels: labels},
		{Type: "picker", Name: "mode", Label: "Как получать данные с другого устройства", Value: route.Mode,
			Options: []string{"query", "copy"}, OptionLabels: []string{"Запрос без хранения", "Разрешённая копия"}},
	}
	if kind == "mail" {
		for i, name := range mailCopyOptions {
			fields = append(fields, Field{Type: "toggle", Name: "field." + name, Group: "Состав копии",
				Label: mailCopyLabels[i], Value: boolValue(slices.Contains(route.Fields, name))})
		}
	} else {
		contents := "busy"
		if len(route.Fields) > 0 {
			contents = route.Fields[0]
		}
		fields = append(fields, Field{Type: "picker", Name: "calendar_copy", Group: "Состав копии", Label: "Что копировать", Value: contents,
			Options: []string{"busy", "events"}, OptionLabels: []string{"Только интервалы занятости", "Сведения о событиях"}})
	}
	fields = append(fields, Field{Type: "toggle", Name: "confirm_executor", Label: "Подтверждаю смену загрузчика",
		Hint: "Отметьте, если меняете устройство. Загрузка на прежнем экземпляре прекратится."})
	return Component{Type: "form", ID: "source-route-" + kind + "-" + id, Style: formRows, Title: title,
		Caption: state + ". " + status + ".", Fields: fields,
		Submit: &Action{Action: "save_source_route", Target: kind + "/" + id, Label: "Сохранить"}}, nil
}

func (s *Server) sourceRouteActions(req actionRequest) (string, error) {
	if req.Action != "save_source_route" {
		return "", errUnhandled
	}
	if !req.owner {
		return "", fmt.Errorf("назначение источников доступно только хозяину")
	}
	kind, id, ok := strings.Cut(req.Target, "/")
	if !ok || (kind != "mail" && kind != "calendar") {
		return "", fmt.Errorf("неизвестный тип источника")
	}
	var found bool
	for _, account := range s.eng.Accounts() {
		if account.Name == id {
			conf := s.eng.MailConf(id)
			found = kind == "mail" || supportsGoogleCalendar(conf) || conf.Auth == store.AuthEWS
			break
		}
	}
	if !found {
		return "", fmt.Errorf("источник не найден")
	}

	s.sourceRouteMu.Lock()
	defer s.sourceRouteMu.Unlock()
	st := s.eng.Store()
	current, err := st.SourceRoute(kind, id)
	if err != nil {
		return "", err
	}
	route := store.SourceRoute{Kind: kind, ID: id, Executor: req.Params["executor"], Mode: req.Params["mode"]}
	if route.Executor != current.Executor && !truthy(req.Params["confirm_executor"]) {
		return "", fmt.Errorf("подтвердите смену загрузчика")
	}
	if route.Mode == "copy" {
		if kind == "calendar" {
			route.Fields = []string{req.Params["calendar_copy"]}
		} else {
			route.Fields, _ = checkedParams(req.Params, "field", mailCopyOptions)
		}
	}
	return devicesScreen, st.SetSourceRoute(route)
}
