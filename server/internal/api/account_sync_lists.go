package api

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func accountSyncPage(kind, account string) string {
	return "account-sync:" + kind + "~" + url.QueryEscape(account)
}

func (s *Server) buildAccountSyncList(doc *Document, screen string, limit int) error {
	suffix := strings.TrimPrefix(screen, "account-sync:")
	kind, encoded, _ := strings.Cut(suffix, "~")
	encoded, item, _ := strings.Cut(encoded, "~")
	name, err := url.QueryUnescape(encoded)
	if err != nil {
		return err
	}
	account, ok := mailAccountByName(s.eng.Accounts(), name)
	if !ok {
		return fmt.Errorf("почтовая учётная запись не найдена")
	}
	doc.Active, doc.Layout, doc.Subheading = "inbox", "read", account.Username
	doc.ToolbarActions = []Action{calendarLink(entityAddr(mailScreen, account.Name, mailTabSync), "Синхронизация")}
	if limit <= 0 {
		limit = 50
	}
	switch kind {
	case "contacts":
		if !s.hasCalendarToken(account.Name) {
			return fmt.Errorf("подключите адресную книгу для этого ящика")
		}
		doc.Heading = "Адресная книга"
		list, stamp, err := s.eng.Store().AddressBook(account.Name)
		if err != nil {
			return err
		}
		doc.ToolbarActions = append(doc.ToolbarActions, Action{Action: "calendar_google_contacts", Target: account.Name, Label: "Обновить"})
		if stamp == "" {
			doc.Components = append(doc.Components, emptyState("Адресная книга ещё не загружена", "Нажмите «Обновить».", "person.crop.circle"))
		}
		if len(list) == 0 && stamp != "" {
			doc.Components = append(doc.Components, emptyState("Контактов пока нет", "", "person.crop.circle"))
		}
		for _, contact := range list[:min(len(list), limit)] {
			label := contact.Name
			if label == "" && len(contact.Emails) > 0 {
				label = contact.Emails[0]
			}
			if label == "" && len(contact.Phones) > 0 {
				label = contact.Phones[0]
			}
			if label == "" {
				label = "(без имени)"
			}
			doc.Components = append(doc.Components, Component{Type: "row", Subtitle: label,
				Caption: strings.Join(contact.Emails, ", "), Meta: strings.Join(contact.Phones, ", ")})
		}
		doc.rows = min(len(list), limit)
	case "notes", "note":
		doc.Heading = "Заметки"
		folder := imapNotesFolder(s.eng.MailConf(account.Name))
		if folder == "" {
			return fmt.Errorf("учётная запись не показывает папку заметок")
		}
		sess, err := s.eng.DialMailbox(account.Name)
		if err != nil {
			return err
		}
		defer sess.Close()
		if kind == "note" {
			id, err := strconv.ParseUint(item, 10, 32)
			if err != nil || id == 0 {
				return fmt.Errorf("неверный адрес заметки")
			}
			text, err := sess.FetchRichIn(folder, []uint32{uint32(id)})
			if err != nil {
				return err
			}
			note, ok := text[uint32(id)]
			if !ok {
				return fmt.Errorf("заметка недоступна")
			}
			doc.ToolbarActions = append(doc.ToolbarActions, calendarLink(accountSyncPage("notes", account.Name), "Все заметки"))
			doc.Components = append(doc.Components, Component{Type: "row", Expanded: true, Expandable: true, Detail: note.Text})
			return nil
		}
		uids, err := sess.UIDsIn(folder)
		if err != nil {
			return err
		}
		rows, err := sess.FetchIn(folder, uids[:min(len(uids), limit)])
		if err != nil {
			return err
		}
		for _, row := range rows {
			doc.Components = append(doc.Components, Component{Type: "row", Subtitle: subjectOr(row.Subject),
				Caption: row.Snippet, Actions: []Action{
					calendarLink(accountSyncPage("note", account.Name)+"~"+strconv.FormatUint(uint64(row.UID), 10), "Открыть")}})
		}
		doc.rows = len(rows)
		if len(rows) == 0 {
			doc.Components = append(doc.Components, emptyState("В папке ещё нет заметок", "", "note.text"))
		}
	default:
		return fmt.Errorf("неизвестный раздел синхронизации")
	}
	return nil
}

func imapNotesFolder(conf *store.MailConf) string {
	for _, folder := range conf.Folders {
		name := strings.ToLower(folder)
		if name == "notes" || name == "заметки" || name == "inbox.notes" {
			return folder
		}
	}
	return ""
}
