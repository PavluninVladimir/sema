package engine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/emersion/go-imap/v2"
)

type MailPosition struct {
	Account, Folder string
	UID, Validity   uint32
	PageKey         string `json:"PageKey,omitempty"`
	Before          uint32 `json:"Before,omitempty"`
}

func (e *Engine) ClientMailboxes(account string) ([]mail.Mailbox, error) {
	if _, err := e.mailClientAccount(account, false); err != nil {
		return nil, err
	}
	sess, err := e.DialMailbox(account)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.Mailboxes()
}

func (e *Engine) ClientFolder(pos MailPosition, limit int) (uint32, []mail.FolderEntry, error) {
	if _, err := e.mailClientAccount(pos.Account, false); err != nil {
		return 0, nil, err
	}
	sess, err := e.DialMailbox(pos.Account)
	if err != nil {
		return 0, nil, err
	}
	defer sess.Close()
	return sess.FolderEntries(pos.Folder, limit)
}

func (e *Engine) ClientFolderMessage(pos MailPosition, body, files bool) (mail.FolderMessage, error) {
	if _, err := e.mailClientAccount(pos.Account, false); err != nil {
		return mail.FolderMessage{}, err
	}
	sess, err := e.DialMailbox(pos.Account)
	if err != nil {
		return mail.FolderMessage{}, err
	}
	defer sess.Close()
	return sess.OpenFolderMessage(pos.Folder, pos.UID, pos.Validity, body, files)
}

func (e *Engine) ClientFolderAttachment(pos MailPosition, index int) (*mail.Attachment, error) {
	if _, err := e.mailClientAccount(pos.Account, false); err != nil {
		return nil, err
	}
	sess, err := e.DialMailbox(pos.Account)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.FolderAttachment(pos.Folder, pos.UID, pos.Validity, index)
}

func (e *Engine) DraftFromMailbox(pos MailPosition, mode string, quote bool) (store.MailDraft, error) {
	account, err := e.mailClientAccount(pos.Account, false)
	if err != nil {
		return store.MailDraft{}, err
	}
	forward := mode == "forward"
	var entry mail.FolderMessage
	if !forward && quote {
		// DeskOpen читает исходный текст, а не сокращённую выжимку для поиска.
		entry, err = e.DeskReadLetter(pos, mail.FolderEntry{})
	} else {
		// При записи черновика текст уже пришёл из редактора.
		entry, err = e.ClientFolderMessage(pos, forward, forward)
	}
	if err != nil {
		return store.MailDraft{}, err
	}
	draft := store.MailDraft{Account: account.Name, Subject: entry.Subject}
	if !forward {
		m := &store.Message{FromAddr: entry.FromAddr, FromName: entry.FromName, Date: entry.Date, Snippet: entry.Snippet, ReplyTo: entry.ReplyTo,
			To: strings.Join(entry.To, " "), Cc: strings.Join(entry.Cc, " "),
			MessageID: entry.MessageID, Refs: strings.Join(entry.Refs, " ")}
		setReplyContent(&draft, m, account.Username, mode)
		if quote {
			draft.Content.Text = replyQuote(m, mail.ReplyText(entry.Body.Text, entry.Body.HTML))
		}
		return draft, nil
	}
	setForwardContent(&draft, entry.FromAddr, entry.Date, entry.Body.Text)
	for _, f := range entry.Files {
		draft.Content.Files = append(draft.Content.Files, store.MailDraftFile{Name: f.Filename, Data: f.Data})
	}
	return draft, nil
}

func (e *Engine) FlagClientMail(pos MailPosition, action string) error {
	if _, err := e.mailClientAccount(pos.Account, true); err != nil {
		return err
	}
	sess, err := e.DialMailbox(pos.Account)
	if err != nil {
		return err
	}
	defer sess.Close()
	if e.MailboxReadOnly(pos.Account) {
		return fmt.Errorf("ящик работает в режиме «только читать»")
	}
	return sess.ChangeFolderFlag(pos.Folder, pos.UID, pos.Validity, action)
}

func (e *Engine) MoveClientMail(ctx context.Context, pos MailPosition, operation, destination string) error {
	if _, err := e.mailClientAccount(pos.Account, true); err != nil {
		return err
	}
	sess, conf, err := e.dialConfigured(pos.Account)
	if err != nil {
		return err
	}
	defer sess.Close()
	boxes, err := sess.Mailboxes()
	if err != nil {
		return err
	}
	switch operation {
	case "archive":
		destination = conf.Archive
		if destination == "" {
			destination = mail.SpecialFolder(boxes, imap.MailboxAttrArchive, "Archive", "Архив")
		}
	case "trash":
		destination = mail.SpecialFolder(boxes, imap.MailboxAttrTrash, "Trash", "Deleted Items", "Корзина", "Удалённые")
	case "move":
	default:
		return fmt.Errorf("неизвестное действие с папкой")
	}
	if destination == pos.Folder {
		return nil
	}
	valid := false
	for _, box := range boxes {
		if box.Name == destination && box.Selectable() {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("папка назначения недоступна в этом ящике")
	}
	entry, err := sess.OpenFolderMessage(pos.Folder, pos.UID, pos.Validity, true, true)
	if err != nil {
		return err
	}
	if err := e.preserveClientMail(ctx, pos, entry); err != nil {
		return fmt.Errorf("сохранение в архив Сёмы: %w", err)
	}
	if e.MailboxReadOnly(pos.Account) {
		return fmt.Errorf("ящик работает в режиме «только читать»")
	}
	return sess.MoveFolderEntry(pos.Folder, pos.UID, pos.Validity, destination)
}

// preserveClientMail записывает копию до переноса, не меняя решение спам-фильтра.
func (e *Engine) preserveClientMail(ctx context.Context, pos MailPosition, entry mail.FolderMessage) error {
	id := strings.TrimSpace(entry.MessageID)
	if id == "" {
		hash := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d", pos.Account, pos.Folder, pos.Validity, pos.UID)))
		id = fmt.Sprintf("<folder-%x@sema.local>", hash[:16])
	}
	m := &store.Message{Account: pos.Account, MessageID: id, UID: entry.UID,
		FromAddr: entry.FromAddr, FromName: entry.FromName, Subject: entry.Subject, Date: entry.Date,
		Snippet: clip(entry.Body.Text, 300), Status: store.StatusArchived, Reason: "сохранено перед переносом",
		InReplyTo: strings.Join(entry.InReplyTo, " "), Refs: strings.Join(entry.Refs, " "),
		ReplyTo: entry.ReplyTo, To: strings.Join(entry.To, " "), Cc: strings.Join(entry.Cc, " "), ListUnsub: entry.ListUnsub}
	if err := e.store.InsertMessage(m); err != nil {
		return err
	}
	if m.ID == 0 {
		var err error
		m, err = e.store.MailboxMessage(pos.Account, id)
		if err != nil {
			return err
		}
	}
	if entry.Body.Text != "" || entry.Body.HTML != "" {
		if err := e.store.SaveBody(m.ID, store.Body{Text: entry.Body.Text, HTML: entry.Body.HTML}); err != nil {
			return err
		}
	}
	for _, file := range entry.Files {
		if err := e.processAttachment(ctx, m, file); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) DeskMailboxes(account string, directory *ews.PreviewFolders) ([]mail.CountedMailbox, error) {
	acct, err := e.mailClientAccount(account, false)
	if err != nil {
		return nil, err
	}
	var sess *mail.Session
	if e.isEWS(acct) {
		sess, err = e.dialEWSPreview(account, true, nil, directory)
	} else {
		sess, err = e.DialMailbox(account)
	}
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.DeskMailboxes()
}

// DeskFolder запрашивает только конверты. Внутренние адреса Exchange
// разрешаем при открытии, чтобы не загружать MIME всей страницы.
func (e *Engine) DeskFolder(pos MailPosition, limit int, directory *ews.PreviewFolders) (mail.HeaderPage, error) {
	acct, err := e.mailClientAccount(pos.Account, false)
	if err != nil {
		return mail.HeaderPage{}, err
	}
	var ids sync.Map
	var sess *mail.Session
	if e.isEWS(acct) {
		sess, err = e.dialEWSPreview(pos.Account, true, func(uid uint32, id string) { ids.Store(uid, id) }, directory)
	} else {
		sess, err = e.DialMailbox(pos.Account)
	}
	if err != nil {
		return mail.HeaderPage{}, err
	}
	defer sess.Close()
	page, err := sess.FolderPage(pos.Folder, limit, pos.Validity, pos.Before)
	for i, entry := range page.Entries {
		if id, ok := ids.Load(entry.UID); ok {
			page.Entries[i].ExchangeID = id.(string)
		}
	}
	return page, err
}
