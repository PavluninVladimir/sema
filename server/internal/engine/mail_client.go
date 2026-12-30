package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (e *Engine) mailClientAccount(name string, write bool) (config.Mail, error) {
	account, ok := e.accountByName(name)
	if !ok {
		return account, fmt.Errorf("ящик не найден")
	}
	if write && e.MailboxReadOnly(account.Name) {
		return account, fmt.Errorf("ящик работает в режиме «только читать»")
	}
	return account, nil
}

func (e *Engine) DraftFromArchive(id int64, mode string) (store.MailDraft, error) {
	var draft store.MailDraft
	m, err := e.store.Message(id)
	if err != nil {
		return draft, err
	}
	draft.Account, draft.Subject = e.accountOr(m.Account), mail.DecodeHeader(m.Subject)
	m.FromName = mail.DecodeHeader(m.FromName)
	account, err := e.mailClientAccount(draft.Account, false)
	if err != nil {
		return draft, err
	}
	bodies, err := e.store.Bodies([]int64{id})
	if err != nil {
		return draft, err
	}
	b := bodies[id]
	display := mail.RichBody{Text: b.Text, HTML: b.HTML}
	display.ShowCalendarReply(mail.ParseCalendarReply(m.Snippet).Text)
	if mode != "forward" {
		setReplyContent(&draft, m, account.Username, mode)
		draft.Content.Text = replyQuote(m, mail.ReplyText(display.Text, display.HTML))
		return draft, nil
	}
	body := display.Text
	if body == "" {
		body = m.Snippet
	}
	setForwardContent(&draft, m.FromAddr, m.Date, body)
	files, err := e.store.AttachmentsOfMessage(id)
	if err != nil {
		return draft, err
	}
	total := 0
	for _, f := range files {
		if f.Size > int64(mail.MaxOutgoingBytes-total) {
			return draft, fmt.Errorf("общий размер вложений исходного письма превышает 20 МиБ")
		}
		data, err := e.FileBytes(f)
		if err != nil {
			return draft, fmt.Errorf("вложение %q недоступно: %w", f.Filename, err)
		}
		total += len(data)
		if total > mail.MaxOutgoingBytes {
			return draft, fmt.Errorf("общий размер вложений исходного письма превышает 20 МиБ")
		}
		draft.Content.Files = append(draft.Content.Files, store.MailDraftFile{Name: f.Filename, Data: data})
	}
	return draft, nil
}

func setReplyContent(draft *store.MailDraft, m *store.Message, own, mode string) {
	to := replyRecipients(m, own)
	if len(to) == 0 && mode == "reply" {
		for _, addr := range strings.Fields(m.To) {
			if !strings.EqualFold(addr, own) {
				to = append(to, addr)
				break
			}
		}
	}
	if mode == "all" {
		seen := map[string]bool{strings.ToLower(own): true}
		for _, addr := range to {
			seen[strings.ToLower(addr)] = true
		}
		var cc []string
		for i, field := range []string{m.To, m.Cc} {
			for _, addr := range strings.Fields(field) {
				key := strings.ToLower(addr)
				if seen[key] {
					continue
				}
				seen[key] = true
				if i == 0 {
					to = append(to, addr)
				} else {
					cc = append(cc, addr)
				}
			}
		}
		draft.Content.Cc = strings.Join(cc, ", ")
	}
	draft.Content.To = strings.Join(to, ", ")
	draft.Content.InReplyTo, draft.Content.References = m.MessageID, strings.Fields(m.Refs)
}

// Цитируем только выбранное письмо. В соседних письмах цепочки могут
// быть другие адресаты и сведения, не предназначенные для этого ответа.
func replyQuote(m *store.Message, body string) string {
	sender := strings.Join(strings.Fields(m.FromName), " ")
	if addr := strings.TrimSpace(m.FromAddr); sender == "" {
		sender = addr
	} else if addr != "" && !strings.EqualFold(addr, sender) {
		sender += " <" + addr + ">"
	}
	if sender == "" {
		sender = "Исходное письмо"
	}
	if !m.Date.IsZero() {
		sender += " · " + m.Date.Local().Format("02.01.2006 15:04")
	}
	if strings.TrimSpace(body) == "" {
		body = mail.DisplayText(m.Snippet)
	}
	header := "\n\n" + sender + ":"
	body = strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(body))
	if body == "" {
		return header
	}
	return header + "\n> " + strings.ReplaceAll(body, "\n", "\n> ")
}

func setForwardContent(draft *store.MailDraft, from string, date time.Time, body string) {
	if !strings.HasPrefix(strings.ToLower(draft.Subject), "fwd:") {
		draft.Subject = "Fwd: " + draft.Subject
	}
	draft.Content.Text = "\n\n---------- Пересылаемое письмо ----------\nОт: " +
		from + "\nДата: " + date.Format(time.RFC1123Z) + "\n\n" + body
}

func (e *Engine) SaveClientDraft(draft store.MailDraft) error {
	if _, err := e.mailClientAccount(draft.Account, true); err != nil {
		return err
	}
	return e.store.SaveMailDraft(draft, "")
}

// SendClientDraft отправляет снимок формы после атомарного резервирования ревизии.
func (e *Engine) SendClientDraft(draft store.MailDraft) error {
	account, err := e.mailClientAccount(draft.Account, true)
	if err != nil {
		return err
	}
	if err := RequireSource(e.store, "mail", account.Name); err != nil {
		return err
	}
	if !e.sendsByEWS(account.Name) {
		if _, err := e.smtpConf(account.Name); err != nil {
			return err
		}
	}
	draft.Content.SentAt = time.Now().UTC()
	m, err := clientOutgoingMessage(draft, account.Username, mail.NewID(account.Username), draft.Content.SentAt)
	if err != nil {
		return err
	}
	raw, err := mail.Build(m)
	if err != nil {
		return err
	}
	id := "<" + m.ID + ">"
	if err := e.store.SaveMailDraft(draft, id); err != nil {
		return err
	}
	if e.MailboxReadOnly(account.Name) {
		err = fmt.Errorf("ящик переведён в режим «только читать»")
	} else {
		err = e.sendFrom(account.Name, account.Username, m.Recipients(), raw)
	}
	state, detail := store.MailDraftSent, ""
	if err != nil {
		state, detail = store.MailDraftEditing, err.Error()
		if errors.Is(err, mail.ErrSMTPUnknown) {
			state = store.MailDraftUnknown
		}
	}
	if finishErr := e.store.FinishMailDraft(draft.ID, draft.Revision+1, state, detail); finishErr != nil {
		return fmt.Errorf("результат отправки требует сверки: %w", finishErr)
	}
	if state == store.MailDraftSent {
		e.saveClientSentArchive(account.Name, m)
	}
	return nil
}

func clientOutgoingMessage(draft store.MailDraft, sender, id string, date time.Time) (mail.Message, error) {
	m := mail.Message{
		From: sender, Subject: draft.Subject, Text: draft.Content.Text,
		ID: strings.Trim(id, "<>"), Date: date,
		InReplyTo: draft.Content.InReplyTo, References: draft.Content.References,
	}
	rich, priority, err := mail.DraftHTML(draft.Content.Text, draft.Content.Format)
	if err != nil {
		return m, err
	}
	m.HTML, m.Priority = rich, priority
	if err := m.ApplySignature(draft.Content.Signature, draft.Content.Format); err != nil {
		return m, err
	}
	for i, value := range []string{draft.Content.To, draft.Content.Cc, draft.Content.Bcc} {
		addr, err := mail.ParseRecipients(value)
		if err != nil {
			return m, err
		}
		switch i {
		case 0:
			m.To = addr
		case 1:
			m.Cc = addr
		case 2:
			m.Bcc = addr
		}
	}
	for _, file := range draft.Content.Files {
		m.Files = append(m.Files, mail.OutgoingFile{Name: file.Name, Data: file.Data})
	}
	return m, nil
}

func (e *Engine) saveClientSentArchive(account string, m mail.Message) {
	out := &store.Message{
		Account: account, MessageID: "<" + strings.Trim(m.ID, "<>") + ">", Date: m.Date, FromAddr: m.From,
		Subject: m.Subject, Snippet: clip(m.Text, 300), Status: store.StatusArchived,
		Direction: "out", Reason: "отправлено из Сёмы", InReplyTo: strings.Trim(m.InReplyTo, "<>"),
		Refs: strings.Join(m.References, " "), To: strings.Join(m.To, " "), Cc: strings.Join(m.Cc, " "),
	}
	if err := e.store.InsertMessage(out); err == nil && out.ID > 0 {
		_ = e.store.SaveBody(out.ID, store.Body{Text: m.Text, HTML: m.HTML})
	}
}

// SyncClientSent проверяет доставку по исходящей копии и записывает копию только
// по явному действию владельца и когда SMTP уже подтвердил приём.
func (e *Engine) SyncClientSent(id string, appendCopy bool) error {
	draft, err := e.store.MailDraft(id)
	if err != nil {
		return err
	}
	if draft.MessageID == "" || draft.State == store.MailDraftEditing {
		return fmt.Errorf("письмо ещё не отправлялось")
	}
	if draft.State == store.MailDraftSending && time.Since(draft.UpdatedAt) < 3*time.Minute {
		return fmt.Errorf("попытка отправки ещё выполняется")
	}
	account, err := e.mailClientAccount(draft.Account, appendCopy)
	if err != nil {
		return err
	}
	sess, err := e.DialMailbox(draft.Account)
	if err != nil {
		return err
	}
	defer sess.Close()
	folder, found, err := sess.SentCopy(draft.MessageID)
	if err != nil {
		return err
	}
	sentAt := draft.Content.SentAt
	if sentAt.IsZero() {
		sentAt = draft.UpdatedAt
	}
	m, err := clientOutgoingMessage(draft, account.Username, draft.MessageID, sentAt)
	if err != nil {
		return err
	}
	if !found {
		if draft.State != store.MailDraftSent || !appendCopy {
			return fmt.Errorf("сервер пока не показал письмо в папке %q", folder)
		}
		if draft.CopyState != "" {
			return fmt.Errorf("результат записи копии требует сверки; повторное добавление остановлено")
		}
		if e.sendsByEWS(account.Name) {
			// письмо ушло через EWS, и копию Exchange положил сам: своя
			// вторая копия была бы дублем
			return fmt.Errorf("копию в папку %q Exchange кладёт сам, а она пока не видна — проверьте позже", folder)
		}
		raw, err := mail.Build(m)
		if err != nil {
			return err
		}
		if e.MailboxReadOnly(account.Name) {
			return fmt.Errorf("ящик работает в режиме «только читать»")
		}
		if err := e.store.ClaimMailSentCopy(id); err != nil {
			return err
		}
		if err := sess.AppendSentCopy(folder, raw); err != nil {
			return fmt.Errorf("результат записи копии требует сверки: %w", err)
		}
	}
	if err := e.store.ConfirmMailSentCopy(id); err != nil {
		return err
	}
	e.saveClientSentArchive(account.Name, m)
	return nil
}
