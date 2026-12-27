package api

import (
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func isMailSyncScreen(screen string) bool {
	section, _, tab := splitEntity(screen)
	return section == mailScreen && tab == mailTabSync
}

func (s *Server) calendarMailAccount(name string) (config.Mail, error) {
	account, ok := mailAccountByName(s.eng.Accounts(), name)
	if !ok {
		return account, fmt.Errorf("почтовая учётная запись не найдена")
	}
	conf := s.eng.MailConf(account.Name)
	if !supportsGoogleCalendar(conf) {
		return account, fmt.Errorf("для этой почтовой учётной записи адаптер Google Календаря недоступен")
	}
	return account, nil
}

func supportsGoogleCalendar(conf *store.MailConf) bool {
	return conf.Auth == store.AuthGoogle || strings.EqualFold(conf.Host, "imap.gmail.com")
}

func (s *Server) buildMailSync(doc *Document, acc config.Mail, conf *store.MailConf) error {
	if doc.deskLive {
		s.deskSyncForm(doc, acc.Name, conf)
	}
	rows := []Component{{Type: "row", Subtitle: "Письма", Caption: "IMAP",
		Actions: []Action{{Action: "$goto", Target: "inbox@" + acc.Name, Label: "Открыть почту"}}}}
	if doc.deskLive && conf.Auth == store.AuthEWS {
		rows[0].Caption = "Exchange"
		rows = append(rows, Component{Type: "row", Subtitle: "Календарь", Caption: "Exchange · основной календарь · только чтение", Actions: []Action{calendarLink(calendarScreen, "Открыть календарь")}})
	} else if supportsGoogleCalendar(conf) {
		rows = append(rows, Component{Type: "row", Subtitle: "Календарь", Caption: "Google Calendar",
			Actions: []Action{calendarLink(calendarScreen, "Открыть календарь")}})
	} else {
		rows = append(rows, Component{Type: "row", Subtitle: "Календарь", Caption: "Для этого подключения адаптер пока недоступен"})
	}
	notes := Component{Type: "row", Subtitle: "Заметки", Caption: "В списке папок IMAP нет папки заметок"}
	if imapNotesFolder(conf) != "" {
		notes.Caption = "Папка IMAP"
		notes.Actions = []Action{calendarLink(accountSyncPage("notes", acc.Name), "Открыть заметки")}
	}
	book := Component{Type: "row", Subtitle: "Адресная книга", Caption: "Для этого подключения адаптер пока недоступен"}
	if supportsGoogleCalendar(conf) && s.hasCalendarToken(acc.Name) {
		book.Caption = "Google Контакты"
		book.Actions = []Action{calendarLink(accountSyncPage("contacts", acc.Name), "Открыть адресную книгу")}
	} else if supportsGoogleCalendar(conf) {
		book.Caption = "Подключите Google ниже"
	}
	rows = append(rows, notes, book)
	doc.Components = append(doc.Components, Component{Type: "section", Title: "Синхронизация", Children: rows})
	if supportsGoogleCalendar(conf) {
		return s.buildCalendarGoogle(doc, acc)
	}
	return nil
}
