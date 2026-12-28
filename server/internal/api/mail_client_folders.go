package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/htmlsafe"
	"github.com/PavluninVladimir/sema/server/internal/mail"
)

func clientPosition(pos engine.MailPosition) string {
	data, _ := json.Marshal(pos)
	return base64.RawURLEncoding.EncodeToString(data)
}

func parseClientPosition(code string, letter bool) (engine.MailPosition, error) {
	var pos engine.MailPosition
	if len(code) > 4096 {
		return pos, fmt.Errorf("адрес папки слишком длинный")
	}
	data, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || json.Unmarshal(data, &pos) != nil || strings.ContainsAny(pos.Folder, "\x00\r\n") ||
		(letter && (pos.Before != 0 || pos.PageKey != "" || pos.Folder == "" || pos.UID == 0 || pos.Validity == 0)) {
		return pos, fmt.Errorf("некорректный адрес письма или папки")
	}
	return pos, nil
}

func (s *Server) buildClientFolders(doc *Document, part, code string, limit int) error {
	if code == "" && part == "folders" {
		doc.Heading = "Почтовые ящики"
		for _, account := range s.eng.Accounts() {
			pos := clientPosition(engine.MailPosition{Account: account.Name})
			c := Component{Type: "row", Subtitle: account.Username,
				Actions: []Action{mailClientLink("folders~"+pos, "Папки")}}
			if s.eng.MailboxReadOnly(account.Name) {
				c.Meta = "Только чтение"
			}
			doc.Components = append(doc.Components, c)
		}
		if len(doc.Components) == 0 {
			empty := emptyState("Нет почтовых ящиков", "Папки ящика видны здесь, когда ящик подключён.", "envelope")
			empty.Actions = []Action{{Action: "$goto", Target: mailScreen, Label: "Ящики", Style: "primary"}}
			doc.Components = append(doc.Components, empty)
		}
		return nil
	}
	pos, err := parseClientPosition(code, part == "letter")
	if err != nil {
		return err
	}
	account := engine.MailPosition{Account: pos.Account}
	doc.Subheading = pos.Account
	if part == "folders" {
		doc.Heading = "Папки"
		doc.Components = append(doc.Components, backCrumb(mailClientScreen+"folders", "Почтовые ящики", pos.Account))
		boxes, err := s.eng.ClientMailboxes(pos.Account)
		if err != nil {
			return err
		}
		for _, box := range boxes {
			if box.Selectable() {
				account.Folder = box.Name
				doc.Components = append(doc.Components, Component{Type: "row", Subtitle: box.Name,
					Actions: []Action{mailClientLink("folder~"+clientPosition(account), "Открыть")}})
			}
		}
		return nil
	}
	account.Folder = pos.Folder
	if doc.deskLive && len(doc.ToolbarActions) > 0 {
		doc.ToolbarActions[0].Target = mailClientScreen + "new~" + pos.Account
	}
	if part == "letter" {
		return s.buildClientFolderLetter(doc, pos, code, clientPosition(account))
	}
	if pos.Folder == "" {
		return fmt.Errorf("выберите папку")
	}
	doc.Heading = pos.Folder
	back := mailClientScreen + "folders~" + clientPosition(engine.MailPosition{Account: pos.Account})
	if doc.pwaLive {
		back = deskFoldersPage
	}
	doc.Components = append(doc.Components, backCrumb(back, "Папки", pos.Folder))
	var validity uint32
	var entries []mail.FolderEntry
	if doc.deskLive {
		if pos.UID != 0 || (pos.Before != 0 && (pos.Validity == 0 || pos.PageKey != deskPageKey(doc, account.Folder, pos.Validity))) {
			return fmt.Errorf("подключение изменилось, откройте папку заново")
		}
		cursor := account
		if pos.Before != 0 {
			cursor.Before, cursor.Validity = pos.Before, pos.Validity
		}
		var page deskMailValue
		page, err = s.deskPage(doc, cursor, min(limit, 100))
		validity, entries = page.validity, page.entries
		if err == nil {
			doc.MailPage = &deskMailPage{Total: page.total, Key: deskPageKey(doc, account.Folder, validity)}
			if page.next != 0 {
				cursor.Before, cursor.Validity, cursor.PageKey = page.next, validity, doc.MailPage.Key
				doc.MailPage.Next = mailClientScreen + "folder~" + clientPosition(cursor)
			}
		}
	} else {
		validity, entries, err = s.eng.ClientFolder(account, limit)
	}
	if err != nil {
		if doc.deskLive || doc.pwaLive {
			deskFolderFailure(doc, "folder~"+code, "Не удалось открыть папку", err)
			return nil
		}
		return err
	}
	doc.rows = len(entries)
	if doc.deskLive {
		s.deskFolderRows(doc, account, validity, entries)
		return nil
	}
	if doc.pwaLive {
		crumb := doc.Components
		menu := doc.ToolbarMenu
		s.deskFolderRows(doc, account, validity, entries)
		doc.Components = append(crumb, doc.Components...)
		doc.ToolbarMenu = append(menu, mailClientLink("folder~"+clientPosition(account), "Обновить папку"))
		return nil
	}
	if len(entries) == 0 {
		doc.Components = append(doc.Components, emptyState("В папке нет писем",
			"Сёма показывает папку так, как она лежит на почтовом сервере, и ничего в ней не меняет, пока вы не нажмёте.", "envelope"))
	}
	for _, entry := range entries {
		pos.UID, pos.Validity = entry.UID, validity
		c := Component{Type: "row", Subtitle: subjectOr(entry.Subject), Caption: entry.FromAddr,
			Meta: clientMailState(entry, s.now()), Actions: []Action{mailClientLink("letter~"+clientPosition(pos), "Открыть")}}
		doc.Components = append(doc.Components, c)
	}
	return nil
}

// clientMailState — дата по-человечески («вчера в 18:40», «5 декабря»), как в
// уведомлениях, и пометки строчными словами
func clientMailState(entry mail.FolderEntry, now time.Time) string {
	status := humanWhen(entry.Date, now)
	if !entry.Seen {
		status += " · не прочитано"
	}
	if entry.Starred {
		status += " · со звездой"
	}
	return status
}

func (s *Server) buildClientFolderLetter(doc *Document, pos engine.MailPosition, code, parent string) error {
	var entry mail.FolderMessage
	var err error
	var loading bool
	var source deskSourceKey
	if doc.pwaLive {
		if cfg := s.eng.DeskMailConfig(pos.Account); cfg != nil && !cfg.Skipped(pos.Folder) {
			source = deskMailboxKey(pos.Account, cfg)
		}
	}
	if doc.deskLive {
		var page deskMailValue
		page, err = s.deskPage(doc, pos, 0)
		entry = page.letter
		loading = page.picturesLoading
	} else {
		entry, err = s.eng.ClientFolderMessage(pos, true, false)
	}
	if err != nil {
		if doc.deskLive || doc.pwaLive {
			doc.ActiveTab, doc.Heading = mailClientScreen+"folder~"+parent, "Письмо"
			doc.Components = append(doc.Components, backCrumb(doc.ActiveTab, pos.Folder, doc.Heading))
			deskFolderFailure(doc, "letter~"+code, "Не удалось открыть письмо", err)
			return nil
		}
		return err
	}
	if doc.deskLive {
		doc.MailSender = newDeskSender(doc.deskSource, entry.FromName, entry.FromAddr)
	} else if doc.pwaLive && source.name != "" && entry.UID == pos.UID {
		if cfg := s.eng.DeskMailConfig(pos.Account); cfg != nil && !cfg.Skipped(pos.Folder) && deskMailboxKey(pos.Account, cfg) == source {
			doc.MailSender = newDeskSender(source, entry.FromName, entry.FromAddr)
			if doc.MailSender != nil && (doc.MailSender.Exchange || entry.Body.HTML != "") {
				s.deskData.mail.rememberPWASender(pwaLetterKey(source, pos), entry.FromAddr, s.now())
			}
		}
	}
	doc.Heading = subjectOr(entry.Subject)
	doc.Subheading = entry.FromAddr + " · " + clientMailState(entry.FolderEntry, s.now())
	doc.Components = append(doc.Components, backCrumb(mailClientScreen+"folder~"+parent, pos.Folder, "Письмо"))
	// главное действие письма — «Ответить» ниже; «Написать» в шапке остаётся
	// обычной кнопкой, иначе на экране две заливки
	for i := range doc.ToolbarActions {
		doc.ToolbarActions[i].Style = ""
	}
	if doc.deskLive {
		doc.ActiveTab = mailClientScreen + "folder~" + parent
		if entry.FromName != "" && !strings.EqualFold(entry.FromName, entry.FromAddr) {
			doc.Subheading = entry.FromName + " · " + doc.Subheading
		}
		s.deskLetterContent(doc, mailClientScreen+"letter~"+code, entry, "", "В письме нет текста.", loading)
	} else {
		row := Component{Type: "row", Layout: "wide", Subtitle: entry.FromName,
			Detail: entry.Body.Text, Expanded: true, Expandable: true}
		if doc.pwaLive && doc.MailSender != nil && entry.FromAddr != "" && strings.TrimSpace(entry.Body.HTML) != "" {
			row.Frame = folderMessagePath + code
			row.FrameImages = htmlsafe.Clean(entry.Body.HTML, false).Images
		}
		doc.Components = append(doc.Components, row)
	}
	var rows []Component
	for i, name := range entry.FileNames {
		path := fmt.Sprintf("/api/mail-incoming/%s/files/%d", code, i)
		caption := ""
		if doc.deskLive && i < len(entry.Parts) {
			f := entry.Parts[i]
			if f.ID != "" {
				path += "?part=" + fileToken(f.ID)
			}
			if f.Size > 0 {
				caption = humanBytes(f.Size)
			}
		}
		rows = append(rows, Component{Type: "row", Subtitle: name, Caption: caption, Actions: []Action{{Action: "$open", Target: path, Label: "Скачать"}}})
	}
	if doc.deskLive {
		addDeskFiles(doc, rows, entry.Parts)
	} else {
		doc.Components = append(doc.Components, rows...)
	}
	if s.eng.MailboxReadOnly(pos.Account) {
		doc.Components = append(doc.Components, Component{Type: "text", Style: "callout", Title: "Только читать.",
			Text: "Ящик в этом режиме: отвечать, переносить и помечать письма отсюда нельзя."})
		return nil
	}
	// одна заливка на экран — «Ответить»; остальное обычными кнопками, а
	// пометки и корзина — в «···» шапки (ux-audit-fixes 8.1, 8.2)
	reply := mailClientLink("live-reply~"+code, "Ответить")
	reply.Style = "primary"
	all, forward := mailClientLink("live-all~"+code, "Ответить всем"), mailClientLink("live-forward~"+code, "Переслать")
	all.Style, forward.Style = "plain", "plain"
	doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{reply, all, forward,
		{Action: "mail_client_move", Target: code + ".archive", Label: "Архивировать"}}})
	read, readLabel, star, starLabel := "read", "Пометить прочитанным", "star", "Поставить звезду"
	if entry.Seen {
		read, readLabel = "unread", "Пометить непрочитанным"
	}
	if entry.Starred {
		star, starLabel = "unstar", "Снять звезду"
	}
	doc.ToolbarMenu = append(doc.ToolbarMenu,
		Action{Action: "mail_client_flag", Target: code + "." + read, Label: readLabel},
		Action{Action: "mail_client_flag", Target: code + "." + star, Label: starLabel},
		Action{Action: "mail_client_move", Target: code + ".trash", Label: "В корзину…", Style: "destructive",
			Confirm: "Переместить письмо в корзину ящика?", ConfirmOK: "В корзину"})
	options := []string{}
	if doc.deskLive {
		for _, name := range doc.deskTargets {
			if name != pos.Folder {
				options = append(options, name)
			}
		}
	} else {
		boxes, err := s.eng.ClientMailboxes(pos.Account)
		if err != nil {
			doc.Components = append(doc.Components, Component{Type: "text", Text: "Список папок временно недоступен"})
			return nil
		}
		for _, box := range boxes {
			if box.Selectable() && box.Name != pos.Folder {
				options = append(options, box.Name)
			}
		}
	}
	if len(options) > 0 {
		doc.Components = append(doc.Components, Component{Type: "form", ID: "mail-move",
			Fields: []Field{{Type: "picker", Name: "destination", Label: "Папка назначения", Options: options}},
			Submit: &Action{Action: "mail_client_move", Target: code + ".move", Label: "Переместить"}})
	}
	return nil
}

func (s *Server) updateClientFolder(req actionRequest) (string, error) {
	code, operation, _ := strings.Cut(req.Target, ".")
	pos, err := parseClientPosition(code, true)
	if err != nil {
		return "", err
	}
	next := mailClientScreen + "letter~" + code
	if req.Action == "mail_client_flag" {
		err = s.eng.FlagClientMail(pos, operation)
	} else {
		err = s.eng.MoveClientMail(req.ctx, pos, operation, req.Params["destination"])
		pos.UID, pos.Validity = 0, 0
		next = mailClientScreen + "folder~" + clientPosition(pos)
	}
	if req.desk && err == nil {
		s.deskData.folders.expireAccount(pos.Account)
		if req.Action == "mail_client_flag" {
			s.deskData.mail.appliedFlag(pos, operation)
		} else {
			s.deskData.mail.forget(pos.Account, "")
		}
	}
	return next, err
}
