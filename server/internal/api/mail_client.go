package api

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"

	outmail "github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const mailClientScreen = "mail-client:"

func mailClientLink(page, label string) Action {
	return Action{Action: "$goto", Target: mailClientScreen + page, Label: label}
}

// backCrumb — обратный путь строкой над содержимым: «‹ Родитель / здесь».
// Кнопка «‹ …» в шапке спорила с главным действием экрана за ряд кнопок и
// на телефоне уезжала под заголовок.
func backCrumb(target, parent, here string) Component {
	return Component{Type: "crumb", Title: here,
		Actions: []Action{{Action: "$goto", Target: target, Label: parent}}}
}

func (s *Server) buildMailClient(doc *Document, page string, limit int) error {
	doc.Active, doc.Layout = "inbox", "read"
	doc.Tabs = []Filter{{ID: "inbox", Title: "Письма"}, {ID: mailClientScreen + "folders", Title: "Папки"},
		{ID: mailClientScreen + "drafts", Title: "Черновики"}, {ID: mailClientScreen + "sent", Title: "Отправленные"}}
	part, tail, _ := strings.Cut(page, "~")
	doc.ActiveTab = mailClientScreen + part
	doc.ToolbarActions = []Action{mailClientLink("new", "Написать")}
	doc.ToolbarActions[0].Style = "primary"
	switch part {
	case "project":
		return s.mailProjectPage(doc, tail)
	case "unlinked":
		return s.unlinkedMail(doc, tail, limit)
	case "folders", "folder", "letter":
		doc.ActiveTab = mailClientScreen + "folders"
		return s.buildClientFolders(doc, part, tail, limit)
	case "sent", "drafts":
		sent := part == "sent"
		doc.Heading = "Черновики"
		if sent {
			doc.Heading = "Отправленные"
		}
		list, err := s.eng.Store().MailDrafts(sent, limit)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			// пустое место объясняет себя: что здесь бывает и что сделать
			why := "Черновик появляется, когда письмо сохранено, но не отправлено. Новое письмо — «Написать» в шапке."
			if sent {
				why = "Здесь письма, отправленные из Сёмы. Отправленное из почтовой программы лежит в папке ящика — «Папки»."
			}
			doc.Components = append(doc.Components, emptyState("Здесь пока нет писем", why, "envelope"))
		}
		for _, draft := range list {
			doc.Components = append(doc.Components, Component{Type: "row", Subtitle: subjectOr(draft.Subject),
				Caption: draft.Account, Meta: mailDraftStatus(draft.State, draft.Detail),
				Actions: []Action{mailClientLink("draft~"+draft.ID, "Открыть")}})
		}
		return nil
	case "draft":
		doc.ActiveTab = mailClientScreen + "drafts"
		draft, err := s.eng.Store().MailDraft(tail)
		if err != nil {
			return err
		}
		if draft.State == store.MailDraftSent {
			doc.ActiveTab = mailClientScreen + "sent"
		}
		return s.buildClientCompose(doc, draft, part)
	case "new", "reply", "all", "forward", "live-reply", "live-all", "live-forward":
		draft, err := s.initialMailDraft(page, doc.desk)
		if err != nil {
			return err
		}
		// В веб-редакторе ответ начинается с пустого поля. В приложении на Mac цитата редактируется вместе с подписью.
		if !doc.desk && (part == "reply" || part == "all") {
			draft.Content.Text = ""
		}
		draft.ID = rand.Text()
		doc.ActiveTab = mailClientScreen + "drafts"
		return s.buildClientCompose(doc, draft, part)
	default:
		return fmt.Errorf("неизвестный экран почты")
	}
}

func mailDraftStatus(state, detail string) string {
	switch state {
	case store.MailDraftSent:
		if detail != "" {
			return "Отправлено. " + detail
		}
		return "Отправлено"
	case store.MailDraftSending, store.MailDraftUnknown:
		return "Отправка требует сверки"
	default:
		return detail
	}
}

func (s *Server) initialMailDraft(page string, quote bool) (store.MailDraft, error) {
	part, tail, _ := strings.Cut(page, "~")
	switch part {
	case "new":
		return store.MailDraft{Account: tail}, nil
	case "reply", "all", "forward":
		id, err := strconv.ParseInt(tail, 10, 64)
		if err != nil {
			return store.MailDraft{}, err
		}
		return s.eng.DraftFromArchive(id, part)
	case "live-reply", "live-all", "live-forward":
		ref, err := parseClientPosition(tail, true)
		if err != nil {
			return store.MailDraft{}, err
		}
		return s.eng.DraftFromMailbox(ref, strings.TrimPrefix(part, "live-"), quote)
	default:
		return store.MailDraft{}, fmt.Errorf("неизвестный источник письма")
	}
}

func (s *Server) buildClientCompose(doc *Document, draft store.MailDraft, part string) error {
	doc.Heading, doc.ToolbarActions = "Новое письмо", nil
	switch strings.TrimPrefix(part, "live-") {
	case "reply":
		doc.Heading = "Ответить"
	case "all":
		doc.Heading = "Ответить всем"
	case "forward":
		doc.Heading = "Пересылка"
	case "draft":
		doc.Heading = "Черновик"
	}
	status := mailDraftStatus(draft.State, draft.Detail)
	if draft.State == store.MailDraftSent {
		doc.Heading = subjectOr(draft.Subject)
		doc.Subheading = status
	} else if status != "" {
		// беда отправки — своим блоком над письмом, а не строкой текста
		doc.Components = append(doc.Components, Component{Type: "alarm", Subtitle: status,
			Caption: "Письмо могло уйти, а могло и нет: перед повтором сверьте с папкой «Отправленные» ящика"})
	}
	if draft.State != "" && draft.State != store.MailDraftEditing {
		addMailDraftPreview(doc, draft)
		if draft.CopyState == "saved" {
			doc.Components = append(doc.Components, Component{Type: "text", Style: "secondary", Text: "Копия есть в папке ящика"})
		} else {
			actions := []Action{{Action: "mail_sent_verify", Target: draft.ID, Label: "Сверить с ящиком"}}
			if draft.State == store.MailDraftSent && draft.CopyState == "" && !s.eng.MailboxReadOnly(draft.Account) {
				actions = append(actions, Action{Action: "mail_sent_copy", Target: draft.ID,
					Label: "Сохранить копию в ящике", Confirm: "Сохранить копию в «Отправленных» ящика?"})
			}
			doc.Components = append(doc.Components, Component{Type: "button", Actions: actions})
		}
		return nil
	}

	var accounts, labels []string
	for _, a := range s.eng.Accounts() {
		if !s.eng.MailboxReadOnly(a.Name) {
			accounts = append(accounts, a.Name)
			label := a.Name
			if addr, err := mail.ParseAddress(a.Username); err == nil && !strings.EqualFold(addr.Address, a.Name) {
				label += " · " + addr.Address
			}
			labels = append(labels, label)
		}
	}
	if len(accounts) == 0 {
		if draft.Revision > 0 {
			addMailDraftPreview(doc, draft)
		}
		empty := emptyState("Нет ящика для отправки", "Все ящики только читают или ещё не подключены. Подключите ящик с правом записи.", "envelope")
		empty.Actions = []Action{{Action: "$goto", Target: mailScreen, Label: "Ящики", Style: "primary"}}
		doc.Components = append(doc.Components, empty)
		return nil
	}
	account := draft.Account
	if account == "" || s.eng.MailboxReadOnly(account) {
		account = accounts[0]
	}
	content := draft.Content
	target := draft.ID + "." + strconv.FormatInt(draft.Revision, 10)
	fields := []Field{
		{Type: "picker", Name: "account", Label: "От кого", Value: account, Options: accounts, OptionLabels: labels},
		{Type: "text", Name: "to", Label: "Кому", Value: content.To, Hint: "Адреса через запятую"},
		// копия и скрытая копия нужны редко — под «Ещё 2 поля», пока пусты
		{Type: "text", Name: "cc", Label: "Копия", Value: content.Cc, More: content.Cc == ""},
		{Type: "text", Name: "bcc", Label: "Скрытая копия", Value: content.Bcc, More: content.Bcc == ""},
		{Type: "text", Name: "subject", Label: "Тема", Value: draft.Subject},
		// письмо пишут люди: обычный шрифт, а не моноширинный редактор кода
		{Type: "textarea", Name: "body", Label: "Текст", Value: content.Text},
	}
	newDraft := part != "draft" && draft.Revision == 0
	if doc.deskLive || doc.pwaLive {
		isNew := newMailSignature(part, draft)
		for _, name := range accounts {
			raw, sig := s.signatureBook(name).pick(isNew)
			fields[0].Signatures = append(fields[0].Signatures, raw)
			if newDraft && name == account && sig != "" {
				content.Signature = raw
				fields[5].Value = "\n\n" + sig + content.Text
			}
		}
	}
	if doc.desk || doc.pwaLive {
		fields = append(fields, Field{Type: "mail-format", Name: "format", Value: content.Format})
		if doc.pwaLive || content.Signature != "" && doc.deskLive {
			fields = append(fields, Field{Type: "mail-format", Name: "signature", Value: content.Signature})
		}
	}
	for i, file := range content.Files {
		fields = append(fields, Field{Type: "toggle", Name: fmt.Sprintf("keep_%d", i),
			Label: file.Name, Value: "true", Hint: "Оставить вложение"})
	}
	fields = append(fields, Field{Type: "file", Name: "files", Label: "Вложения", Hint: "До 20 МиБ суммарно"})
	doc.Components = append(doc.Components, Component{Type: "form", ID: "mail-editor", Style: "mail-compose", Fields: fields,
		Submit:  &Action{Action: "mail_draft_save", Target: target, Label: "Сохранить черновик"},
		Actions: []Action{{Action: "mail_draft_send", Target: target, Label: "Отправить", Style: "primary"}}})
	// разрушительное — в «···» шапки, а не кнопкой под формой (ux-audit-fixes 8.2)
	if draft.Revision > 0 {
		doc.ToolbarMenu = append(doc.ToolbarMenu, Action{Action: "mail_draft_delete", Target: target,
			Label: "Удалить черновик…", Confirm: "Удалить этот черновик? Письмо не отправлено, вернуть его будет нельзя.",
			ConfirmOK: "Удалить", Style: "destructive"})
	}
	return nil
}

func addMailDraftPreview(doc *Document, draft store.MailDraft) {
	content := draft.Content
	props := []Prop{{Label: "От кого", Value: draft.Account}}
	for _, field := range []Prop{{Label: "Кому", Value: content.To}, {Label: "Копия", Value: content.Cc},
		{Label: "Скрытая копия", Value: content.Bcc}} {
		if field.Value != "" {
			props = append(props, field)
		}
	}
	row := Component{Type: "row", Layout: "wide", Subtitle: subjectOr(draft.Subject), Props: props,
		Detail: content.Text, Expanded: true, Expandable: true}
	doc.Components = append(doc.Components, row)
	for i, file := range content.Files {
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: file.Name,
			Actions: []Action{{Action: "$open", Target: fmt.Sprintf("/api/mail-drafts/%s/files/%d", draft.ID, i),
				Label: "Скачать"}}})
	}
}

func (s *Server) clientMailActions(req actionRequest) (string, error) {
	switch req.Action {
	case "desk_mail_link", "desk_mail_unlink":
		if !req.pwa {
			return "", errUnhandled
		}
		return s.mailProjectAction(req)
	case "desk_mail_signature":
		if !req.pwa {
			return "", errUnhandled
		}
		if req.Screen != entityAddr(mailScreen, req.Target, "signatures") {
			return "", fmt.Errorf("Откройте настройки подписей выбранного ящика")
		}
		return s.saveDeskMailPreferences(req)
	case "mail_sent_verify", "mail_sent_copy":
		if !validMailDraftID(req.Target) {
			return "", fmt.Errorf("некорректный адрес письма")
		}
		return mailClientScreen + "draft~" + req.Target, s.eng.SyncClientSent(req.Target, req.Action == "mail_sent_copy")
	case "mail_client_flag", "mail_client_move":
		return s.updateClientFolder(req)
	case "mail_draft_save", "mail_draft_send", "mail_draft_delete":
	default:
		return "", errUnhandled
	}
	id, rev, _ := strings.Cut(req.Target, ".")
	revision, err := strconv.ParseInt(rev, 10, 64)
	if err != nil || revision < 0 || !validMailDraftID(id) {
		return "", fmt.Errorf("некорректная редакция письма")
	}
	st := s.eng.Store()
	after := mailClientScreen + "draft~" + id
	if req.Action == "mail_draft_delete" {
		return mailClientScreen + "drafts", st.DeleteMailDraft(id, revision)
	}

	draft, err := st.MailDraft(id)
	if errors.Is(err, sql.ErrNoRows) && revision == 0 {
		draft, err = s.initialMailDraft(strings.TrimPrefix(req.Screen, mailClientScreen), false)
	}
	if err != nil {
		return "", err
	}
	if draft.Revision != revision || (draft.State != "" && draft.State != store.MailDraftEditing) {
		if req.Action == "mail_draft_send" && draft.MessageID != "" {
			return after, nil
		}
		return "", store.ErrMailDraftChanged
	}
	account, body := req.Params["account"], req.Params["body"]
	if req.pwa {
		// HTML forms can encode the same textarea value with CRLF. Offsets
		// belong to the value in the editor, where line breaks are LF.
		body = strings.ReplaceAll(body, "\r\n", "\n")
	}
	if format, ok := req.Params["format"]; (req.desk || req.pwa) && ok {
		if _, _, err := outmail.DraftHTML(body, format); err != nil {
			return "", err
		}
		draft.Content.Format = format
	} else if draft.Content.Text != body {
		if req.pwa && draft.Content.Format != "" {
			rich, priority, err := outmail.DraftHTML(draft.Content.Text, draft.Content.Format)
			if err != nil || rich != "" || priority != 0 {
				return "", fmt.Errorf("Откройте свежий редактор письма, чтобы сохранить оформление")
			}
		}
		draft.Content.Format = ""
	}
	checkSignatureOwner := req.pwa || req.desk && draft.Revision > 0 && draft.Account != account
	if checkSignatureOwner {
		draft.Content.Signature, err = s.resolveDraftSignature(draft, req, account, body)
		if err != nil {
			return "", err
		}
	}
	draft.ID, draft.Account, draft.Subject = id, account, req.Params["subject"]
	draft.Content.To, draft.Content.Cc, draft.Content.Bcc = req.Params["to"], req.Params["cc"], req.Params["bcc"]
	draft.Content.Text = body
	if raw, ok := req.Params["signature"]; req.desk && !checkSignatureOwner && ok {
		draft.Content.Signature = ""
		if raw != "" {
			sig, err := outmail.ParseSignature(raw)
			if err != nil {
				return "", err
			}
			if strings.Contains(draft.Content.Text, "\n\n"+sig.Text) {
				draft.Content.Signature = raw
			}
		}
	}
	var files []store.MailDraftFile
	for i, f := range draft.Content.Files {
		if req.Params[fmt.Sprintf("keep_%d", i)] == "true" {
			files = append(files, f)
		}
	}
	draft.Content.Files = append(files, req.mailFiles...)
	if err := validateComposeFields(draft); err != nil {
		return "", err
	}
	if req.Action == "mail_draft_save" {
		return after, s.eng.SaveClientDraft(draft)
	}
	err = s.eng.SendClientDraft(draft)
	if errors.Is(err, store.ErrMailDraftChanged) {
		if other, lookupErr := st.MailDraft(id); lookupErr == nil && other.MessageID != "" {
			return after, nil
		}
	}
	return after, err
}

func validMailDraftID(id string) bool {
	return len(id) == 26 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}
