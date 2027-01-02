package api

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func signalLabel(a store.PersonalSignal) string {
	mode := map[string]string{"system": "Уведомление", "push": "Push", "alarm": "Будильник"}[a.Mode]
	zone, err := time.LoadLocation(a.Zone)
	if err != nil {
		zone = time.UTC
	}
	if a.Event != "" {
		if a.Minutes == 0 {
			mode += " · к началу встречи"
		} else {
			mode += fmt.Sprintf(" · за %d мин до встречи", a.Minutes)
		}
	}
	at := a.At
	if at == 0 {
		at = a.Fired
		mode += " · сработало"
	} else if a.Fired != 0 {
		mode += " · повтор"
	}
	return mode + " · " + time.Unix(at, 0).In(zone).Format("02.01.2006 15:04:05") + " " + zone.String()
}

func (s *Server) signalFields(doc *Document, t store.PersonalTask) error {
	if t.Done {
		return nil
	}
	form := &doc.Components[1]
	devices, err := s.eng.Store().PushSubscriptions()
	if err != nil {
		return err
	}
	mode := pick("signal_mode", "Новый сигнал", "system", "system", "alarm")
	mode.OptionLabels = []string{"Системное уведомление", "Будильник каждые 5 минут до подтверждения"}
	if len(devices) > 0 && s.eng.Store().ProfileMode() == store.ProfileNormal {
		mode.Options = append(mode.Options, "push")
		mode.OptionLabels = append(mode.OptionLabels, "Push · все подписанные устройства")
		for _, d := range devices {
			mode.Options = append(mode.Options, "push:"+strconv.FormatInt(d.ID, 10))
			mode.OptionLabels = append(mode.OptionLabels, "Push · "+engine.PushDeviceLabel(d))
		}
	}
	mode.Hint = "Для системных баннеров на Mac включите уведомления в Сёме и в macOS. Будильник повторяет звук пока приложение на Mac открыто."
	zoneLabel := s.eng.Timezone()
	if zoneLabel == "Local" || zoneLabel == "" {
		zoneLabel = "местное время сервера (UTC" + s.calendarTime().In(time.Local).Format("-07:00") + ")"
	}
	form.Fields = append(form.Fields,
		Field{Type: "date", Name: "signal_date", Label: "Дата сигнала", Hint: "Если оставить пустой, используется срок задачи"},
		Field{Type: "text", Name: "signal_time", Label: "Время сигнала · " + zoneLabel, Hint: "14:30 или 14:30:05. Оставьте пустым, если сигнал не нужен."}, mode)
	if t.Version == 0 {
		return nil
	}
	meetings, err := s.eng.Store().SignalMeetings(t.ID)
	if err != nil {
		return err
	}
	if len(meetings) > 0 {
		zone, err := time.LoadLocation(s.eng.Timezone())
		if err != nil {
			return err
		}
		event := pick("signal_event", "По связанной встрече", "", "")
		event.OptionLabels = []string{"Без привязки"}
		for _, m := range meetings {
			event.Options = append(event.Options, m.ID)
			event.OptionLabels = append(event.OptionLabels, time.Unix(m.Starts, 0).In(zone).Format("02.01.2006 15:04")+" · "+m.Title)
		}
		event.Hint = "Вместо даты и времени. Сигнал обновится при переносе встречи."
		form.Fields = append(form.Fields, event, Field{Type: "text", Name: "signal_minutes", Label: "За сколько минут до начала", Hint: "От 0 до 10 080. Пустое поле — в момент начала."})
	}
	all, err := s.eng.Store().PersonalSignals()
	if err != nil {
		return err
	}
	for _, a := range all[t.ID] {
		id := strconv.FormatInt(a.ID, 10)
		label := signalLabel(a)
		if a.Mode == "push" {
			label += " · все устройства"
			if a.Device > 0 {
				label = signalLabel(a) + " · устройство отключено"
				for _, d := range devices {
					if d.ID == a.Device {
						label = signalLabel(a) + " · " + engine.PushDeviceLabel(d)
					}
				}
			}
		}
		actions := []Action{{Action: "personal_signal_stop", Target: id, Label: "Отменить сигнал", Confirm: "Отменить этот сигнал?", ConfirmOK: "Отменить сигнал"}}
		if a.Fired != 0 {
			actions = []Action{{Action: "personal_signal_stop", Target: id, Label: "Подтвердить"}, {Action: "personal_signal_later", Target: id, Label: "Через 5 минут"}}
		}
		workRow(doc, label, "", actions...)
	}
	return nil
}

func (s *Server) parseSignal(p map[string]string, due string) (*store.PersonalSignal, error) {
	date, clock := strings.TrimSpace(p["signal_date"]), strings.TrimSpace(p["signal_time"])
	event, minutes := strings.TrimSpace(p["signal_event"]), strings.TrimSpace(p["signal_minutes"])
	if event == "" && minutes != "" {
		return nil, errors.New("Выберите связанную встречу для сигнала.")
	}
	if clock == "" && date == "" && event == "" {
		return nil, nil
	}
	zone, err := time.LoadLocation(s.eng.Timezone())
	if err != nil {
		return nil, err
	}
	a := &store.PersonalSignal{Mode: p["signal_mode"], Zone: zone.String(), Event: event}
	if event != "" {
		if clock != "" || date != "" {
			return nil, errors.New("Для сигнала по встрече очистите дату и время сигнала.")
		}
		if minutes != "" {
			a.Minutes, err = strconv.ParseInt(minutes, 10, 64)
			if err != nil || a.Minutes < 0 || a.Minutes > 10080 {
				return nil, errors.New("Укажите целое число минут от 0 до 10 080.")
			}
		}
	} else {
		if date == "" {
			date = due
		}
		if date == "" || clock == "" {
			return nil, errors.New("Укажите время и дату сигнала или срок задачи.")
		}
		if strings.Count(clock, ":") == 1 {
			clock += ":00"
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", date+" "+clock, zone)
		if err != nil || at.Format("2006-01-02 15:04:05") != date+" "+clock {
			return nil, errors.New("Проверьте дату и время сигнала. Например, 09:15:30.")
		}
		a.At = at.Unix()
	}
	if a.Mode == "" {
		a.Mode = "system"
	}
	if raw, ok := strings.CutPrefix(a.Mode, "push:"); ok {
		a.Mode = "push"
		a.Device, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || a.Device <= 0 {
			return nil, errors.New("Выберите устройство заново.")
		}
	}
	if a.Mode == "push" {
		if s.eng.Store().ProfileMode() != store.ProfileNormal {
			return nil, errors.New("В этом профиле внешние уведомления недоступны.")
		}
		subs, err := s.eng.Store().PushSubscriptions()
		if err != nil {
			return nil, err
		}
		for _, d := range subs {
			if a.Device == 0 || a.Device == d.ID {
				return a, nil
			}
		}
		return nil, fmt.Errorf("Подключите устройство в настройках уведомлений.")
	}
	return a, nil
}
