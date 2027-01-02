package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type MailControlInfo struct {
	Desk  bool
	Peers []store.ModelPeer
	Links []MailControlLink
}
type MailControlLink struct {
	Account, Peer, Notice, LastSync string
	Fields                          []string
	Grant                           bool
}
type mailController struct {
	offers  map[string]GmailOffer
	verify  func(context.Context, store.MailConf) (store.MailConf, error)
	wake    chan struct{}
	mu      sync.Mutex
	notices sync.Map
}
type mailCopyPacket struct {
	Identity, Cursor string
	Fields           []string
	Data             json.RawMessage `json:",omitempty"`
}

var errMailGrant = errors.New("Проверьте связь с агентом, вход в ящик на сервере и разрешение на выбранные поля")
var errMailCopy = errors.New("Не удалось обновить копию. Сохранённые письма остаются на компьютере")

func (e *Engine) MailControl() MailControlInfo {
	info := MailControlInfo{Desk: e.store.IsSourceDesk(), Peers: e.Federation().ModelPeers()}
	links, _ := e.store.MailLinks()
	for _, l := range links {
		v := MailControlLink{Account: l.Account, Peer: l.Peer, Fields: l.Fields, LastSync: l.LastSync, Grant: l.Grant}
		if note, ok := e.mailControl.notices.Load(l.Account); ok {
			v.Notice = note.(string)
		}
		if !l.Bound {
			v.Notice = "Нужно заново подтвердить связь с агентом"
		}
		info.Links = append(info.Links, v)
	}
	return info
}

// The local display names can differ. Match the login and provider without
// sharing credentials or local configuration through the pairing.
func (e *Engine) mailIdentity(account string) string {
	a, ok := e.accountByName(account)
	if !ok || account == "" {
		return ""
	}
	conf := e.mailConfFor(a)
	login := strings.TrimSpace(conf.Username)
	if login == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(conf.Host))
	if conf.Auth == store.AuthEWS {
		host = conf.EWSURL
	}
	if conf.Auth == store.AuthGoogle {
		host = "gmail"
		login = strings.ToLower(login)
	}
	data, _ := json.Marshal([]string{"mail/v1", login, host, conf.Auth})
	return digestModels(data)
}
func (e *Engine) mailReady(account string) bool {
	can, err := e.store.CanRunSource("mail", account)
	return err == nil && can && e.MailConf(account).Connected != ""
}

func (e *Engine) serveMailCopy(ctx context.Context, peer, op string, raw []byte) ([]byte, error) {
	if e.store.IsSourceDesk() || ctx.Err() != nil {
		return nil, store.ErrFederation
	}
	var req mailCopyPacket
	if json.Unmarshal(raw, &req) != nil || req.Identity == "" || len(req.Data) != 0 || len(req.Cursor) > 1024 || !validCopyFields(req.Fields) {
		return nil, store.ErrFederation
	}
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.store.MailLinks()
	if err != nil {
		return nil, err
	}
	var account string
	for _, l := range links {
		if !l.Grant || !l.Bound || l.Peer != peer || l.Identity != req.Identity || len(req.Fields) > len(l.Fields) || !slices.Equal(req.Fields, l.Fields[:len(req.Fields)]) {
			continue
		}
		if account != "" || e.mailIdentity(l.Account) != req.Identity {
			return nil, store.ErrFederation
		}
		if !e.mailReady(l.Account) {
			paused, err := e.store.PauseBelongsToMailLink(l)
			if err != nil || !paused || op != "mail.pull" {
				return nil, store.ErrFederation
			}
		}
		account = l.Account
	}
	if account == "" {
		return nil, store.ErrFederation
	}
	if op == "mail.pull" {
		req.Data, req.Cursor, err = e.store.ExportMailReplica(account, req.Fields, req.Cursor)
		if err != nil {
			return nil, err
		}
	} else if op != "mail.probe" {
		return nil, store.ErrFederation
	}
	return json.Marshal(req)
}
func validCopyFields(f []string) bool {
	return slices.Equal(f, []string{"headers"}) || slices.Equal(f, []string{"headers", "body"})
}
func (e *Engine) mailRequest(ctx context.Context, l store.MailLink, op string) (mailCopyPacket, error) {
	var response mailCopyPacket
	raw, _ := json.Marshal(mailCopyPacket{Identity: l.Identity, Fields: l.Fields, Cursor: l.Cursor})
	reply, err := e.Federation().ModelRequest(ctx, l.Peer, op, raw)
	if err != nil || json.Unmarshal(reply, &response) != nil || response.Identity != l.Identity || !slices.Equal(l.Fields, response.Fields) || len(response.Cursor) > 1024 {
		return mailCopyPacket{}, errMailGrant
	}
	return response, nil
}

func (e *Engine) ChangeMailControl(ctx context.Context, action, peer, account string, fields []string) error {
	return e.changeMailControl(ctx, action, peer, account, fields, nil)
}
func (e *Engine) TransferReviewedMail(ctx context.Context, peer, account string, fields []string, reviewed map[string]string) error {
	if len(reviewed) == 0 {
		return errMailGrant
	}
	return e.changeMailControl(ctx, "transfer", peer, account, fields, reviewed)
}
func (e *Engine) changeMailControl(ctx context.Context, action, peer, account string, fields []string, reviewed map[string]string) error {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	if peer == "" {
		return errMailGrant
	}
	links, err := e.store.MailLinks()
	if err != nil {
		return err
	}
	desk := e.store.IsSourceDesk()
	switch action {
	case "return", "revoke", "sync":
		for _, l := range links {
			if l.Account != account || l.Peer != peer || l.Grant == desk {
				continue
			}
			if action == "sync" && desk {
				return e.syncMailLink(ctx, l)
			}
			if action == "return" && desk || action == "revoke" && !desk {
				if action == "return" {
					state := e.fullProfileState()
					conf := e.MailConf(l.Account)
					if state.Grant != "" && state.Peer == peer && conf.Host == "imap.gmail.com" && conf.Auth == store.AuthAppPassword {
						return errors.New("Используйте возврат управления профилем: он подтвердит остановку загрузки Gmail на сервере")
					}
				}
				e.mailControl.notices.Delete(account)
				return e.store.RemoveMailLink(l)
			}
		}
		return errMailGrant
	case "grant", "transfer":
		if (action == "transfer") != desk || !validCopyFields(fields) {
			return errMailGrant
		}
	default:
		return errMailGrant
	}
	online := false
	for _, p := range e.Federation().ModelPeers() {
		if p.ID == peer && p.Online {
			online = true
		}
	}
	if !online {
		return errMailGrant
	}
	if !desk {
		id := e.mailIdentity(account)
		if id == "" || !e.mailReady(account) {
			return errors.New("Сначала подключите почтовый ящик на сервере и проверьте вход")
		}
		return e.store.SaveMailLinks([]store.MailLink{{Grant: true, Identity: id, Peer: peer, Account: account, Fields: fields}})
	}
	var planned []store.MailLink
	seen := map[string]bool{}
	for _, a := range e.Accounts() {
		if account != "" && account != a.Name {
			continue
		}
		if slices.ContainsFunc(links, func(l store.MailLink) bool { return l.Account == a.Name }) {
			continue
		}
		route, err := e.store.SourceRoute("mail", a.Name)
		if err != nil {
			return err
		}
		if strings.HasPrefix(route.Executor, "agent:") {
			continue
		}
		if reviewed != nil {
			address := a.Username
			if address == "" {
				address = a.Name
			}
			if reviewed[a.Name] != address {
				return errors.New("состав ящиков изменился, повторите проверку")
			}
		}
		id := e.mailIdentity(a.Name)
		if id == "" || seen[id] {
			return errors.New("Проверьте адреса и дубли ящиков профиля")
		}
		seen[id] = true
		l := store.MailLink{Account: a.Name, Peer: peer, Identity: id, Fields: fields, Previous: route}
		if _, err = e.mailRequest(ctx, l, "mail.probe"); err != nil {
			return fmt.Errorf("%s. %w", a.Name, err)
		}
		planned = append(planned, l)
	}
	if reviewed != nil && len(planned) != len(reviewed) {
		return errors.New("состав ящиков изменился, повторите проверку")
	}
	if len(planned) == 0 {
		return errors.New("Нет доступных ящиков для передачи")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Commit only after every mailbox has passed the server preflight.
	if err = e.store.SaveMailLinks(planned); err != nil {
		return err
	}
	for _, l := range planned {
		e.mailControl.notices.Store(l.Account, "Ожидание первой синхронизации")
	}
	select {
	case e.mailControl.wake <- struct{}{}:
	default:
	}
	return nil
}

func (e *Engine) syncMailLink(ctx context.Context, l store.MailLink) error {
	return e.syncMailLinkPages(ctx, l, false)
}

func (e *Engine) syncMailLinkPages(ctx context.Context, l store.MailLink, untilCurrent bool) (err error) {
	defer func() {
		if err != nil {
			e.mailControl.notices.Store(l.Account, err.Error())
		} else {
			e.mailControl.notices.Delete(l.Account)
		}
	}()
	if !l.Bound || l.Grant || !e.store.IsSourceDesk() || e.mailIdentity(l.Account) != l.Identity {
		return errMailGrant
	}
	route, err := e.store.SourceRoute("mail", l.Account)
	if err != nil || route.Executor != "server" || route.Mode != "copy" || !slices.Equal(route.Fields, l.Fields) {
		return errMailGrant
	}
	for i := 0; untilCurrent || i < 24; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := e.mailRequest(ctx, l, "mail.pull")
		if err != nil {
			return err
		}
		if ctx.Err() != nil || page.Cursor == "" || e.mailIdentity(l.Account) != l.Identity {
			return errMailCopy
		}
		if len(page.Data) > 0 {
			if page.Cursor == l.Cursor || e.store.ApplyMailReplica(l.Account, l.Fields, page.Data) != nil {
				return errMailCopy
			}
		}
		if e.store.AdvanceMailCopy(l, page.Cursor) != nil {
			return errMailCopy
		}
		if len(page.Data) == 0 {
			return nil
		}
		l.Cursor = page.Cursor
	}
	return nil
}

func (e *Engine) runMailCopies(ctx context.Context) {
	if !e.store.IsSourceDesk() {
		return
	}
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		links, _ := e.store.MailLinks()
		for _, l := range links {
			if ctx.Err() != nil {
				return
			}
			if l.Grant {
				continue
			}
			call, cancel := context.WithTimeout(ctx, 12*time.Second)
			_ = e.ChangeMailControl(call, "sync", l.Peer, l.Account, nil)
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-e.mailControl.wake:
		}
	}
}
