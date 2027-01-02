package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Only the request metadata is kept while the receiving owner decides.
type GmailOffer struct {
	ID, Peer, Email string
	Approved        bool
	until           time.Time
	binding         string
}
type gmailEnvelope struct {
	Email, ID string
	Config    *store.MailConf
}
type gmailReply struct{ State, ID string }

func (e *Engine) gmailBinding(peer string) string {
	return e.Federation().MailBinding(peer)
}
func (e *Engine) GmailOffers() []GmailOffer {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	var out []GmailOffer
	for k, o := range e.mailControl.offers {
		if time.Now().After(o.until) || e.gmailBinding(k) != o.binding {
			delete(e.mailControl.offers, k)
			continue
		}
		out = append(out, o)
	}
	return out
}
func (e *Engine) DecideGmail(id string, allow bool) error {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	if e.store.IsSourceDesk() || e.protectedProfile() {
		return store.ErrFederation
	}
	for k, o := range e.mailControl.offers {
		if o.ID == id && time.Now().Before(o.until) && e.gmailBinding(k) == o.binding {
			if !allow {
				delete(e.mailControl.offers, k)
			} else {
				o.Approved = true
				e.mailControl.offers[k] = o
			}
			return nil
		}
	}
	return errors.New("Запрос истёк. Повторите передачу с компьютера")
}
func gmailResult(state, id string) ([]byte, error) { return json.Marshal(gmailReply{state, id}) }
func (e *Engine) receiveGmail(ctx context.Context, peer, op string, data []byte) ([]byte, error) {
	var req gmailEnvelope
	if e.store.IsSourceDesk() || e.protectedProfile() || ctx.Err() != nil || len(data) > 65536 || store.Strict(data, &req, 10) != nil {
		return nil, store.ErrFederation
	}
	a, err := mail.ParseAddress(req.Email)
	if err != nil || len(req.Email) > 254 || a.Address != req.Email || strings.ContainsAny(req.Email, "/\\") || strings.ToLower(req.Email) != req.Email {
		return nil, store.ErrFederation
	}
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	b := e.gmailBinding(peer)
	if b == "" || e.RequireMailSource(req.Email) != nil {
		return nil, store.ErrFederation
	}
	for _, acct := range e.Accounts() {
		if strings.EqualFold(acct.Username, req.Email) || strings.EqualFold(acct.Name, req.Email) {
			return gmailResult("exists", "")
		}
	}
	offers := e.mailControl.offers
	if offers == nil {
		offers = map[string]GmailOffer{}
		e.mailControl.offers = offers
	}
	o := offers[peer]
	valid := o.binding == b && time.Now().Before(o.until) && o.Email == req.Email
	if op == "mail.offer" && req.Config == nil && req.ID == "" {
		if !valid {
			o = GmailOffer{ID: rand.Text(), Peer: peer, Email: req.Email, until: time.Now().Add(10 * time.Minute), binding: b}
			offers[peer] = o
		}
		if o.Approved {
			return gmailResult("ready", o.ID)
		}
		return gmailResult("pending", "")
	}
	if op != "mail.import" || !valid || !o.Approved || o.ID != req.ID || req.Config == nil || req.Config.Username != o.Email || !validGmailTransfer(*req.Config) {
		return nil, store.ErrFederation
	}
	delete(offers, peer)
	verify := e.mailControl.verify
	if verify == nil {
		verify = checkGmailTransfer
	}
	c, err := verify(ctx, *req.Config)
	if err != nil {
		return gmailResult("login", "")
	}
	if ctx.Err() != nil || e.gmailBinding(peer) != b || e.RequireMailSource(c.Username) != nil || e.protectedProfile() {
		return nil, store.ErrFederation
	}
	raw, _ := json.Marshal([]string{"mail/v1", c.Username, c.Host, c.Auth})
	grant := store.MailLink{Grant: true, Account: c.Username, Identity: digestModels(raw), Peer: peer, Fields: []string{"headers", "body"}}
	if err = e.store.ImportGmailControl(c, grant); err != nil {
		return gmailResult("save", "")
	}
	e.TriggerPoll()
	return gmailResult("saved", "")
}

func (e *Engine) TransferGmail(ctx context.Context, peer, account, email string) error {
	if e.protectedProfile() || !e.store.IsSourceDesk() {
		return store.ErrFederation
	}
	c, err := e.gmailTransferConfig(account)
	if err != nil || c.Username != email {
		return errGmailTransfer
	}
	fields := []string{"headers", "body"}
	resume := func() error {
		return e.TransferReviewedMail(ctx, peer, account, fields, map[string]string{account: email})
	}
	call := func(op string, req gmailEnvelope) (gmailReply, error) {
		raw, err := json.Marshal(req)
		var reply gmailReply
		if err != nil {
			return reply, store.ErrFederation
		}
		r, err := e.Federation().ModelRequest(ctx, peer, op, raw)
		if err != nil || store.Strict(r, &reply, 4) != nil {
			return reply, errors.New("Нет ответа сервера. Проверьте связь и повторите передачу для сверки состояния")
		}
		return reply, nil
	}
	r, err := call("mail.offer", gmailEnvelope{Email: email})
	if err != nil {
		return err
	}
	switch r.State {
	case "exists":
		return resume()
	case "pending":
		return ErrGmailPending
	case "ready":
		if r.ID == "" {
			return store.ErrFederation
		}
	default:
		return store.ErrFederation
	}
	r, err = call("mail.import", gmailEnvelope{ID: r.ID, Email: email, Config: &c})
	if err != nil {
		return err
	}
	if r.State == "login" {
		return errors.New("Сервер не смог войти в Gmail. Загрузка осталась на Mac")
	}
	if r.State != "saved" {
		return errors.New("Сервер не сохранил ящик. Загрузка осталась на Mac")
	}
	if err = resume(); err != nil {
		return errors.New("Сервер принял ящик. Повторите передачу для завершения переключения на Mac")
	}
	return nil
}

var ErrGmailPending = errors.New("Ожидается разрешение сервера")
