package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/htmlsafe"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strconv"
	"strings"
)

const deskLetters = mailClientScreen + "received~"

func deskLetterAddress(offset int, id int64, account string) string {
	return deskLetters + strconv.Itoa(offset) + "~" + strconv.FormatInt(id, 10) + "~" + account
}

// Список берётся из локального архива. Явное открытие письма в приложении на Mac может
// догрузить его тело без изменения флагов и анализа содержимого.
func (s *Server) deskMail(doc *Document, screen, account, query string, limit int) error {
	unlinked := strings.HasPrefix(screen, mailClientScreen+"unlinked~")
	address := deskLetterAddress
	if unlinked {
		if !(doc.deskLive || doc.pwaLive) {
			return store.ErrMailProjectChanged
		}
		address = func(offset int, id int64, _ string) string {
			return mailClientScreen + "unlinked~" + strconv.Itoa(offset) + "~" + strconv.FormatInt(id, 10) + "~"
		}
		screen = deskLetters + strings.TrimPrefix(screen, mailClientScreen+"unlinked~")
	}
	offset, selected := 0, int64(0)
	if tail, ok := strings.CutPrefix(screen, deskLetters); ok {
		parts := strings.SplitN(tail, "~", 3)
		if len(parts) != 3 {
			return fmt.Errorf("Откройте входящие заново")
		}
		page, err := strconv.Atoi(parts[0])
		id, idErr := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || page < 0 || page > 1<<30 || idErr != nil || id < 0 {
			return fmt.Errorf("Откройте входящие заново")
		}
		offset, selected, account = page, id, parts[2]
	}
	doc.Active, doc.Heading, doc.Layout = "inbox", "Почта", "read"
	doc.PanelKind, doc.PanelTitle = "mail", "Все входящие"
	if account != "" {
		doc.PanelTitle = account
	}
	doc.Searchable, doc.SearchHint = true, "Поиск по почте"
	inbox := "inbox"
	newPage := "new"
	if account != "" {
		inbox += "@" + account
		newPage += "~" + account
	}
	doc.ActiveTab = inbox
	doc.Active = inbox
	doc.Tabs = append([]Filter{{ID: inbox, Title: "Входящие"}}, deskFolderTabs()...)
	accountsConfigured := s.eng.Accounts()
	if len(accountsConfigured) == 0 {
		doc.Tabs = nil
		doc.PanelKind, doc.PanelTitle, doc.Searchable = "", "", false
		doc.ToolbarActions = []Action{{Action: "$goto", Target: mailScreen, Label: "Подключить ящик", Style: "primary"}}
		doc.Components = []Component{emptyState("Нет подключённых ящиков", "Подключите почту, чтобы получать и отправлять письма.", "envelope")}
		return nil
	}
	for _, cfg := range accountsConfigured {
		if (account == "" || account == cfg.Name) && s.eng.RequireMailSource(cfg.Name) == nil {
			compose := mailClientLink(newPage, "Написать")
			compose.Style = "primary"
			doc.ToolbarActions = []Action{compose}
			break
		}
	}
	doc.ToolbarMenu = []Action{{Action: "refresh", Label: "Обновить"}}
	if selected != 0 {
		doc.ToolbarMenu = append(doc.ToolbarMenu, Action{Action: "$goto", Target: inbox, Label: "К списку писем"})
	}
	limit = min(limit, 100)
	read := s.eng.Store().IncomingPage
	if unlinked {
		read = s.eng.Store().UnlinkedIncomingPage
		doc.PanelTitle = "Без проекта"
		doc.ToolbarActions = append(doc.ToolbarActions, workGo("inbox", "Все входящие"))
	}
	messages, err := read(query, account, offset, limit+1)
	if unlinked && selected == 0 && len(messages) > 0 {
		selected = messages[0].ID
	}
	if err != nil {
		return err
	}
	var projects map[int64][]string
	if doc.deskLive || doc.pwaLive {
		projects, err = s.eng.Store().MailProjectNames(messages)
		if err != nil {
			return err
		}
		doc.MailProjects = true
	}
	if offset > 0 {
		doc.Panel = append(doc.Panel, PanelItem{ID: address(max(0, offset-limit), 0, account), Title: "‹ Новее", Kind: "page"})
	}
	groups := deskThreads(messages[:min(len(messages), limit)])
	var accounts map[string]*store.MailConf
	if doc.desk {
		accounts = s.eng.DeskMailConfigs()
	}
	var current *store.Message
	var calendarText string
	for i, m := range messages {
		if i == limit {
			doc.Panel = append(doc.Panel, PanelItem{ID: address(offset+limit, 0, account), Title: "Старые письма ›", Kind: "page"})
			break
		}
		m.Subject = mail.DecodeHeader(m.Subject)
		m.FromName = mail.DecodeHeader(m.FromName)
		if reply := mail.ParseCalendarReply(m.Snippet); reply.Text != "" {
			m.Snippet = reply.Text
			if selected == m.ID {
				calendarText = reply.Text
			}
			if m.FromName == "" && m.FromAddr == "" {
				m.FromName = reply.Participant
			}
		}
		from := strings.TrimSpace(m.FromName)
		if from == "" {
			from = m.FromAddr
		}
		if from == "" {
			from = "Без отправителя"
		}
		subject := strings.TrimSpace(m.Subject)
		if subject == "" {
			subject = "Без темы"
		}
		stamp := m.Date.Local().Format("02.01.06")
		if m.Date.Local().Format("2006-01-02") == s.calendarTime().Local().Format("2006-01-02") {
			stamp = m.Date.Local().Format("15:04")
		}
		row := PanelItem{DayLabel: deskMailDay(m.Date, s.calendarTime().Local()), ID: address(offset, m.ID, account), Title: from, Subtitle: subject, Meta: stamp, Kind: "letter", Group: groups[i], Preview: mail.CleanSnippet(mail.DisplayText(m.Snippet))}
		if doc.deskLive || doc.pwaLive {
			label := strings.Join(projects[m.ID], ", ")
			if label == "" {
				row.Level = LevelWarn
				label = "Без проекта"
			}
			row.Preview = strings.TrimSuffix(label+" · "+row.Preview, " · ")
		}
		if cfg := accounts[m.Account]; cfg != nil {
			row.SenderKey = senderKey(deskMailboxKey(m.Account, cfg), m.FromAddr)
		}
		doc.Panel = append(doc.Panel, row)
		if selected == m.ID {
			current = m
			doc.ActivePanel = row.ID
		}
	}
	if current == nil {
		var spam []Component
		if doc.pwaLive && selected == 0 && query == "" {
			pending, err := s.eng.Store().ByStatusAccount(store.StatusPending, account, nil, 500)
			if err != nil {
				return err
			}
			if len(pending) > 0 {
				spam = s.spamBySender(pending, limit, account)
				if len(spam) > 0 {
					spam[0].Style = "mail-spam-review"
					if account != "" {
						scopeMailboxSpam(spam[0].Children, pending)
					}
				}
			}
		}
		if selected == 0 && len(messages) > 0 {
			doc.Components = append([]Component{{Type: "text", Style: "mail-empty", Text: "Письмо не выбрано"}}, spam...)
			return nil
		}
		title, detail := "Нет входящих писем", "Обновите почту или выберите другую папку."
		if selected != 0 {
			title, detail = "Письма нет в этом списке", "Выберите письмо слева или вернитесь во входящие."
		} else if query != "" {
			title, detail = "Писем не найдено", "Уточните запрос или очистите поиск."
		}
		doc.Components = append([]Component{emptyState(title, detail, "envelope")}, spam...)
		return nil
	}
	m := current
	cfg := accounts[m.Account]
	if doc.pwaLive {
		// Только открытое письмо. Список и фоновые снимки не получают ключи.
		cfg = s.eng.DeskMailConfig(m.Account)
	}
	if cfg != nil {
		doc.MailSender = newDeskSender(deskMailboxKey(m.Account, cfg), m.FromName, m.FromAddr)
	}
	id := strconv.FormatInt(m.ID, 10)
	bodies, err := s.eng.Store().Bodies([]int64{m.ID})
	if err != nil {
		return err
	}
	body, cached := bodies[m.ID]
	mailRunsHere := s.eng.RequireMailSource(m.Account) == nil
	if !cached && doc.deskLive && !unlinked && !mailRunsHere {
		doc.Notice = &Notice{Text: "Почту загружает другое устройство. Показана локальная копия."}
	}
	if !cached && doc.deskLive && !unlinked && mailRunsHere && m.UID != 0 {
		if m.Account == "" {
			cfg = s.eng.DeskMailConfig("")
		}
		state := s.loadDeskInboxBody(*m, cfg)
		if state.loading {
			doc.Notice = &Notice{Text: "Загружаем текст письма…"}
		} else if state.problem != "" {
			doc.Notice = &Notice{Text: state.problem}
		} else if !state.loaded.IsZero() {
			// The background load can commit after the first Bodies query.
			bodies, err = s.eng.Store().Bodies([]int64{m.ID})
			if err != nil {
				return err
			}
			body = bodies[m.ID]
		}
	}
	entry := mail.FolderMessage{Body: mail.RichBody{Text: body.Text, HTML: body.HTML}}
	if !doc.pwaLive {
		s.archivedDeskPictures(m.ID, &entry)
	}
	entry.Body.ShowCalendarReply(calendarText)
	subject := strings.TrimSpace(m.Subject)
	if subject == "" {
		subject = "Без темы"
	}
	sender := strings.TrimSpace(m.FromName + "  " + m.FromAddr)
	doc.Components = []Component{{Type: "header", Text: subject}, {Type: "row", Subtitle: sender, Caption: m.Date.Local().Format("02.01.2006 15:04") + " · " + m.Account}}
	var actions []Action
	if mailRunsHere && !s.eng.MailboxReadOnly(m.Account) {
		actions = []Action{mailClientLink("reply~"+id, "Ответить"), mailClientLink("all~"+id, "Ответить всем"), mailClientLink("forward~"+id, "Переслать")}
	}
	actions = append(actions, calendarLink("calendar:from-mail~"+id, "В календарь"))
	doc.Components = append(doc.Components, Component{Type: "button", Actions: actions})
	if doc.MailProjects && len(projects[m.ID]) == 0 {
		if err := s.projectRecommendation(doc, m, unlinked); err != nil {
			return err
		}
	}
	emptyBody := "Текст не загружен. Откройте письмо в папке на сервере."
	if !mailRunsHere || m.UID == 0 {
		emptyBody = "Текст письма пока отсутствует в локальной копии."
	}
	if doc.pwaLive {
		// В HTML тело письма открывается существующей изолированной рамкой.
		text := entry.Body.Text
		if strings.TrimSpace(text) == "" {
			text = mail.DisplayText(m.Snippet)
		}
		if strings.TrimSpace(text) == "" {
			text = emptyBody
		}
		letter := Component{Type: "row", ID: "thr-" + id, Detail: text, Expanded: true, Expandable: true}
		if strings.TrimSpace(entry.Body.HTML) != "" {
			letter.Frame = messageBodyAddr(m.ID, false)
			letter.FrameImages = htmlsafe.Clean(entry.Body.HTML, false).Images
			if t, ok := s.eng.MessageTranslation(m.ID); ok && strings.TrimSpace(t.HTML) != "" {
				letter.FrameTranslated = "на «" + t.Lang + "»"
			}
		}
		doc.Components = append(doc.Components, Component{Type: "section", ID: "тело-письма", Children: []Component{letter}})
		if files := s.messageAttachments(m.ID); len(files) > 0 {
			doc.Components = append(doc.Components, Component{Type: "section", Title: "Вложения · " + strconv.Itoa(len(files)), Children: files})
		}
		return nil
	}
	s.deskLetterContent(doc, screen, entry, m.Snippet, emptyBody, false)
	if files := s.messageAttachments(m.ID); len(files) > 0 {
		addDeskFiles(doc, files, entry.Parts)
	}
	return nil
}

func scopeMailboxSpam(rows []Component, messages []*store.Message) {
	idsBySender := make(map[string][]string)
	for _, message := range messages {
		address := strings.ToLower(strings.TrimSpace(message.FromAddr))
		idsBySender[address] = append(idsBySender[address], strconv.FormatInt(message.ID, 10))
	}
	for i := range rows {
		address, grouped := strings.CutPrefix(rows[i].ID, "спам-")
		if !grouped {
			continue
		}
		// The generic sender target expands across all mailboxes. Use the same
		// mail actions with the IDs visible in the selected mailbox instead.
		rows[i].ID = strings.Join(idsBySender[address], ",")
		for j := range rows[i].Actions {
			action := &rows[i].Actions[j]
			if command, found := strings.CutSuffix(action.Action, "_sender"); found && (command == "not_spam" || command == "confirm_spam") {
				action.Action, action.Target = command, rows[i].ID
			}
		}
	}
}
