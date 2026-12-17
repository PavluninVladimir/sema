package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/phone"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const phoneCallsScreen = engine.PhoneScreen

func (s *Server) buildPhoneCalls(doc *Document) {
	service := s.eng.Phone()
	doc.Heading = sectionTitle[phoneCallsScreen]
	doc.Layout = "wide"
	if !doc.offline {
		doc.Components = append(doc.Components, phoneConnection(service))
	}
	mode := s.settingField(engine.PhoneAuto.Key, "mode", "Кто отвечает", "", "")
	mode.Type = "segments"
	mode.Options = []string{"Я отвечаю", "Сёма отвечает"}
	mode.Value = phoneMode(s.eng.Phone().Options().Auto)
	defaultMode := phoneMode(engine.PhoneAuto.DefaultFlag())
	mode.Default = &defaultMode
	doc.Components = append(doc.Components, Component{Type: "form", ID: "phone-options", Title: "Приём звонков", Style: formRows,
		Fields: []Field{
			mode,
			s.settingField(engine.PhoneCloud.Key, "cloud", "Разрешить передачу звука звонков в OpenAI",
				"Учитывается также настройка выхода голосовых в «Моделях и ролях». Звук отправляется при голосовом ответе Сёмы.", ""),
			s.settingField(engine.PhoneFacts.Key, "facts", "Что Сёма может сообщать звонящим", "Эти сведения используются для ответов на вопросы.", ""),
		}, Submit: &Action{Action: "save_phone_options", Label: "Сохранить"}})
	if doc.offline {
		return
	}
	opts := service.Options()
	if !opts.Cloud || opts.Voice.Key == "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: "Для голосового ответа Сёмы разрешите обработку звука и настройте ключ звонков на сервере."})
	}
	doc.Components = append(doc.Components, Component{Type: "form", ID: "phone-outgoing", Title: "Поручить звонок Сёме",
		Style: formRows, Fields: phoneDialFields(),
		Submit: &Action{Action: "phone_dial", Label: "Позвонить сейчас", Style: "primary"}})
	s.buildScheduledCalls(doc)
	journal := Component{Type: "section", ID: "phone-journal", Title: "Журнал звонков"}
	entries, err := service.Journal.List()
	switch {
	case err != nil:
		journal.Children = []Component{{Type: "text", Text: "Журнал звонков сейчас недоступен"}}
	case len(entries) == 0:
		journal.Children = []Component{{Type: "text", Text: "Звонков пока нет"}}
	default:
		for _, entry := range entries[:min(len(entries), 50)] {
			direction := "Входящий"
			if entry.Direction == "outgoing" {
				direction = "Исходящий"
			}
			row := Component{Type: "row", Layout: "wide", Subtitle: direction, Caption: entry.Number,
				Meta: strings.TrimSuffix(whenText(entry.Started.Format(time.RFC3339))+" · "+entry.Purpose, " · ")}
			for _, clip := range []struct{ name, title string }{{"caller.wav", "Звук собеседника"}, {"sema.wav", "Ответы Сёмы"}, {"transcript.txt", "Расшифровка"}} {
				query := url.Values{"id": {entry.ID}, "track": {clip.name}}
				row.Actions = append(row.Actions, Action{Action: "$open", Target: "/api/phone/recording?" + query.Encode(), Label: clip.title})
			}
			journal.Children = append(journal.Children, row)
		}
	}
	doc.Components = append(doc.Components, journal)
}

func phoneMode(auto bool) string {
	if auto {
		return "Сёма отвечает"
	}
	return "Я отвечаю"
}

func phoneConnection(service *phone.Service) Component {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, err := service.Client.Status(ctx)
	state := Component{Type: "row", Layout: "wide", Subtitle: "Телефон", Caption: "Профиль звонков HFP подключён", Level: LevelOK}
	switch {
	case err != nil:
		state.Caption, state.Level = err.Error(), LevelWarn
	case !status.Connected:
		state.Caption, state.Level = "Подключите уже сопряжённый телефон к Raspberry Pi", LevelWarn
	case !status.AudioConfigured:
		state.Caption, state.Level = "HFP подключён. Настройте звук разговора.", LevelWarn
	}
	connect := Component{Type: "section", ID: "phone-connection", Title: "Подключение", Children: []Component{state}}
	if last := service.Last(); last != "" {
		connect.Children = append(connect.Children, Component{Type: "row", Layout: "wide", Subtitle: "Последнее действие", Caption: last})
	}
	for _, call := range status.Calls {
		if row := phoneCallRow(call); row.Subtitle != "" {
			connect.Children = append(connect.Children, row)
		}
	}
	return connect
}

func phoneDialFields() []Field {
	return []Field{{Type: "text", Name: "number", Label: "Номер телефона"}, {Type: "text", Name: "purpose", Label: "Цель звонка"}}
}

func phoneStepLabel(a store.Assignment, step store.AssignStep) string {
	return fmt.Sprintf("№%d · %s · шаг %d · %s", a.ID, a.Goal, step.N, step.Text)
}

func (s *Server) phoneSteps() ([]store.Assignment, error) {
	return s.eng.Store().Assignments(30, store.AssignDraft, store.AssignActive, store.AssignPaused, store.AssignWaiting)
}

func (s *Server) buildScheduledCalls(doc *Document) {
	section := Component{Type: "section", ID: "phone-scheduled", Title: "Звонки по поручению"}
	assignments, err := s.phoneSteps()
	calls, queueErr := s.eng.Store().PendingAssignmentCalls()
	if err != nil || queueErr != nil {
		section.Children = []Component{{Type: "text", Text: "Поручения сейчас недоступны"}}
		doc.Components = append(doc.Components, section)
		return
	}
	var options []string
	for _, a := range assignments {
		for _, step := range a.Steps {
			if step.State == store.StepTodo {
				options = append(options, phoneStepLabel(a, step))
			}
		}
	}
	if len(options) > 0 {
		fields := append([]Field{{Type: "picker", Name: "assignment_step", Options: options, Label: "Шаг поручения"}}, phoneDialFields()...)
		section.Children = append(section.Children, Component{Type: "form", ID: "phone-schedule", Style: formRows, Fields: fields,
			Submit: &Action{Action: "phone_schedule", Label: "Запланировать звонок"}})
	} else {
		section.Children = append(section.Children, Component{Type: "text", Text: "Здесь можно привязать звонок к шагу открытого поручения."})
	}
	for _, call := range calls {
		section.Children = append(section.Children, Component{Type: "row", Layout: "wide",
			Subtitle: fmt.Sprintf("Поручение №%d · шаг %d", call.Assignment, call.Step), Caption: call.StepText,
			Meta: call.Number + " · " + call.Purpose, Actions: []Action{{Action: "phone_unschedule",
				Target: fmt.Sprintf("%d/%d", call.Assignment, call.Step), Label: "Отменить звонок"}}})
	}
	doc.Components = append(doc.Components, section)
}

func phoneCallRow(call phone.Call) Component {
	row := Component{Type: "row", Layout: "wide", Caption: call.Number}
	hangup := Action{Action: "phone_hangup", Target: call.ID, Label: "Завершить"}
	switch call.State {
	case "incoming":
		row.Subtitle = "Входящий звонок"
		hangup.Label = "Отклонить"
		row.Actions = []Action{{Action: "phone_answer", Target: call.ID, Label: "Принять", Style: "primary"}, hangup}
	case "active":
		row.Subtitle = "Идёт разговор"
		row.Actions = []Action{{Action: "$open", Target: "/api/phone/media?call=" + url.QueryEscape(call.ID), Label: "Взять разговор", Style: "primary"}, hangup}
	case "dialing", "alerting":
		row.Subtitle = "Исходящий звонок"
		row.Actions = []Action{hangup}
	}
	return row
}

func (s *Server) phoneActions(req actionRequest) (string, error) {
	service := s.eng.Phone()
	ctx := req.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	switch req.Action {
	case "save_phone_options":
		if len([]rune(req.Params["facts"])) > 6000 {
			return "", errors.New("сведения для звонков должны занимать не более 6000 знаков")
		}
		switch req.Params["mode"] {
		case "Я отвечаю":
			req.Params["auto"] = "false"
		case "Сёма отвечает":
			req.Params["auto"] = "true"
		default:
			return "", errors.New("выберите режим ответа на звонки")
		}
		return phoneCallsScreen, s.saveSettings(req, settingParam{"auto", engine.PhoneAuto.Key, "режим звонков"},
			settingParam{"cloud", engine.PhoneCloud.Key, "передача звука звонков"}, settingParam{"facts", engine.PhoneFacts.Key, "сведения для звонков"})
	case "phone_answer":
		return phoneCallsScreen, service.Client.Answer(ctx, req.Target)
	case "phone_hangup":
		return phoneCallsScreen, service.Client.Hangup(ctx, req.Target)
	case "phone_dial":
		return phoneCallsScreen, service.StartOutgoing(strings.TrimSpace(req.Params["number"]), strings.TrimSpace(req.Params["purpose"]))
	case "phone_schedule":
		return phoneCallsScreen, s.schedulePhoneCall(req)
	case "phone_unschedule":
		idText, stepText, _ := strings.Cut(req.Target, "/")
		id, _ := strconv.ParseInt(idText, 10, 64)
		step, _ := strconv.Atoi(stepText)
		err := s.eng.Store().CancelAssignmentCall(id, step)
		s.eng.Changed(phoneCallsScreen)
		return phoneCallsScreen, err
	}
	return "", errUnhandled
}

func (s *Server) schedulePhoneCall(req actionRequest) error {
	number, purpose := strings.TrimSpace(req.Params["number"]), strings.TrimSpace(req.Params["purpose"])
	if err := phone.ValidateDial(number, purpose); err != nil {
		return err
	}
	assignments, err := s.phoneSteps()
	if err != nil {
		return err
	}
	for _, a := range assignments {
		for _, step := range a.Steps {
			if step.State == store.StepTodo && req.Params["assignment_step"] == phoneStepLabel(a, step) {
				err := s.eng.Store().ScheduleAssignmentCall(store.AssignmentCall{
					Assignment: a.ID, Step: step.N, StepText: step.Text, Number: number, Purpose: purpose,
				})
				s.eng.Changed(phoneCallsScreen)
				return err
			}
		}
	}
	return errors.New("выберите актуальный шаг поручения")
}

func (s *Server) handlePhoneRecording(w http.ResponseWriter, r *http.Request) {
	if !s.mayAdmin(r) {
		http.Error(w, "записи доступны владельцу", http.StatusForbidden)
		return
	}
	query := r.URL.Query()
	file, err := s.eng.Phone().Journal.Attachment(query.Get("id"), query.Get("track"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, file)
}
