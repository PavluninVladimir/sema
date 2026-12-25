package api

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) deskMailboxStatus(name string, c *store.MailConf) deskResult[deskFolder] {
	conf := s.eng.DeskMailConfigs()[name]
	if conf == nil {
		return deskResult[deskFolder]{}
	}
	key := deskMailboxKey(name, conf)
	r := s.deskData.folders.get(key, func() ([]deskFolder, string) { return s.readDeskFolders(key, false) })
	if !r.loaded.IsZero() {
		c.Folders = nil
		for _, f := range r.items {
			c.Folders = append(c.Folders, f.name)
		}
		c.Connected = r.loaded.Format(time.RFC3339)
		c.LastErr = r.problem
	}
	return r
}

var deskIntervals = []string{"1", "2", "5", "10", "15", "30", "60"}

func syncMinutes(c *store.MailConf) int {
	if slices.Contains(deskIntervals, strconv.Itoa(c.SyncMinutes)) {
		return c.SyncMinutes
	}
	return 5
}
func (s *Server) deskSyncForm(doc *Document, name string, c *store.MailConf) {
	mode := "auto"
	if c.SyncMode == "timer" {
		mode = "timer"
	}
	status := s.deskData.syncer.status(name)
	if c.Connected != "" {
		status += " · Папки обновлены " + whenText(c.Connected)
	}
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: "Обновление почты", Caption: status})
	doc.Components = append(doc.Components, Component{Type: "form", ID: "mail-sync-" + name, Style: formRows,
		Fields: []Field{
			{Type: "picker", Name: "mode", Label: "Получать письма", Value: mode, Options: []string{"auto", "timer"}, OptionLabels: []string{"В реальном времени", "По расписанию"}, Hint: "В реальном времени Desk поддерживает соединение с ящиком. Если связь прервётся, Desk подключится снова."},
			{Type: "picker", Name: "minutes", Label: "Интервал проверки", Value: strconv.Itoa(syncMinutes(c)), Options: deskIntervals, OptionLabels: []string{"1 минута", "2 минуты", "5 минут", "10 минут", "15 минут", "30 минут", "1 час"}}},
		Submit: &Action{Action: "desk_mail_sync", Target: name, Label: "Сохранить"}})
}

func (s *Server) saveDeskMailPreferences(req actionRequest) (string, error) {
	if _, ok := mailAccountByName(s.eng.Accounts(), req.Target); !ok {
		return "", fmt.Errorf("Ящик не найден")
	}
	c := s.eng.MailConf(req.Target)
	switch req.Action {
	case "desk_mail_signature":
		return req.Screen, s.saveDeskSignatures(req.Target, req.Params["book"])
	case "desk_mail_sync":
		mode, m := req.Params["mode"], req.Params["minutes"]
		switch mode {
		case "auto":
			// Скрытое поле не меняет последний выбранный интервал расписания.
		case "timer":
			if !slices.Contains(deskIntervals, m) {
				return "", fmt.Errorf("Выберите интервал проверки")
			}
			c.SyncMinutes, _ = strconv.Atoi(m)
		default:
			return "", fmt.Errorf("Выберите режим получения почты")
		}
		c.SyncMode = mode
	default:
		return "", errUnhandled
	}
	if err := s.eng.SaveMailConf(req.Target, c); err != nil {
		return "", err
	}
	return req.Screen, nil
}
