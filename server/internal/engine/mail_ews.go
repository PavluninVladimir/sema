package engine

// Ящики Exchange своего сервера: почта по EWS через переходник mail/ews.
// Всё, что почта делает с ящиком, идёт тем же сеансом mail.Session; здесь
// только вход, номера писем и правило «отказ не повторяется сам».

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const mailSettingsScreen = "settings:mail"

// MailboxScreen — адрес экрана ящика и его вкладки («conn», «send», …;
// пусто — «Обработка»).
func MailboxScreen(account, tab string) string {
	addr := mailSettingsScreen
	if account != "" {
		addr += "@" + account
	}
	if tab != "" {
		addr += "~" + tab
	}
	return addr
}

// mailLoginKey — ключ уведомления «Exchange отказал во входе».
func mailLoginKey(account string) string { return "mail_login:" + account }

// isEWS — ходит ли ящик в Exchange по EWS.
func (e *Engine) isEWS(acct config.Mail) bool {
	if acct.Auth == config.AuthEWS {
		return true
	}
	return e.store.MailConf(acct.Name).Auth == store.AuthEWS
}

// ewsFingerprint — отпечаток того, чем Сёма входит: адрес, логин, пароль.
func ewsFingerprint(acct config.Mail) string {
	return ews.Fingerprint(acct.EWSURL, acct.Username, acct.IMAPPassword())
}

// ewsUse — параметры входа в ящик Exchange, если входить можно. На те же
// адрес, логин и пароль Exchange уже ответил отказом — Сёма на сервер не
// идёт вовсе.
func (e *Engine) ewsUse(kind, name string) (config.Mail, error) {
	acct, c := e.mailAccount(name)
	if err := RequireSource(e.store, kind, acct.Name); err != nil {
		return acct, err
	}
	if c.LoginRefused != "" && c.LoginRefused == ewsFingerprint(acct) {
		return acct, fmt.Errorf("%w: Exchange уже отказал во входе с этим паролем, и Сёма не пробует снова сам, "+
			"чтобы не заблокировать учётную запись; смените пароль или нажмите «Проверить подключение»", ews.ErrLoginRefused)
	}
	return acct, nil
}

// ewsResult запоминает исход входа: отказ — отпечаток и одно уведомление,
// удачу — снятый отпечаток и закрытое уведомление.
func (e *Engine) ewsResult(acct config.Mail, err error) {
	c := e.store.MailConf(acct.Name)
	switch {
	case errors.Is(err, ews.ErrLoginRefused):
		c.LoginRefused = ewsFingerprint(acct)
		c.LastErr = err.Error()
		c.Connected = ""
		_ = e.store.SaveMailConf(acct.Name, c)
		e.notifyEWSRefused(acct.Name, err)
	case err == nil:
		if c.LoginRefused != "" {
			c.LoginRefused = ""
			_ = e.store.SaveMailConf(acct.Name, c)
		}
		e.CloseNotification(mailLoginKey(acct.Name), store.NotifyDone, "вход выполнен")
	}
}

// dialEWS открывает сеанс с ящиком Exchange.
func (e *Engine) dialEWS(name string) (*mail.Session, error) {
	return e.dialEWSMode(name, false)
}

func (e *Engine) dialEWSMode(name string, preview bool) (*mail.Session, error) {
	return e.dialEWSPreview(name, preview, nil, nil)
}
func (e *Engine) dialEWSPreview(name string, preview bool, remember func(uint32, string), directory *ews.PreviewFolders) (*mail.Session, error) {
	acct, err := e.ewsUse("mail", name)
	if err != nil {
		return nil, err
	}
	sess, err := mail.DialEWS(acct, ews.Options{
		Account: acct.Name, BeforeRequest: func() error { return e.RequireMailSource(acct.Name) },
		HeaderPreview: preview, PreviewID: remember, PreviewFolders: directory,
		Cache:          ewsStoreCache{e.store},
		MIMECacheBytes: int64(e.EWSCacheMB()) << 20,
	})
	e.ewsResult(acct, err)
	return sess, err
}

// EWSCacheMB — сколько мегабайт писем Exchange держит один сеанс.
func (e *Engine) EWSCacheMB() int { return int(e.store.SettingInt(mailEWSCacheDef)) }

// sendEWS отправляет готовое письмо через Exchange; копию в «Отправленные»
// Exchange кладёт сам.
func (e *Engine) sendEWS(name string, to []string, msg []byte) error {
	acct, err := e.ewsUse("mail", name)
	if err != nil {
		return err
	}
	err = mail.SendEWS(acct, to, msg)
	if errors.Is(err, ews.ErrLoginRefused) || err == nil {
		e.ewsResult(acct, err)
	}
	return err
}

// sendFrom отправляет письмо из ящика: по SMTP, если он задан, а у ящика
// Exchange своего сервера без SMTP — через EWS.
func (e *Engine) sendFrom(account, from string, to []string, msg []byte) error {
	if err := e.RequireMailSource(account); err != nil {
		return err
	}
	k, err := e.smtpConf(account)
	if err == nil {
		return mail.Send(k, from, to, msg)
	}
	if acct, ok := e.accountByName(account); ok && e.isEWS(acct) {
		return e.sendEWS(acct.Name, to, msg)
	}
	return err
}

// sendsByEWS — уходит ли письмо из ящика через EWS (SMTP не задан).
func (e *Engine) sendsByEWS(account string) bool {
	acct, ok := e.accountByName(account)
	if !ok || !e.isEWS(acct) {
		return false
	}
	return e.MailConf(acct.Name).SMTPHost == ""
}

// notifyEWSRefused — одно уведомление на отказ, а не пуш на каждую задачу.
func (e *Engine) notifyEWSRefused(account string, err error) {
	key := mailLoginKey(account)
	if _, open := e.store.OpenNotificationByKey(key); open {
		return
	}
	_, _ = e.Notify(&store.Notification{
		Key: key, Source: "mail", Level: "alert",
		Title:   "Exchange не пускает ящик " + account,
		Summary: "Сёма остановил почту этого ящика и сам вход не повторяет: иначе учётную запись заблокирует домен.",
		Fields: []store.NotifyField{
			{Label: "Ящик", Value: account},
			{Label: "Ответ сервера", Value: clip(err.Error(), 300)},
			{Label: "Что сделать", Value: "проверить пароль и логин в OWA, затем ввести их на вкладке «Подключение»"},
		},
		Actions: []store.NotifyAction{{Label: "Открыть подключение", Kind: "goto", Screen: MailboxScreen(account, "conn"), Style: "primary"}},
		Ref:     key,
	})
}

// forgetEWSRefusal снимает память об отказе: человек сам просит попробовать.
func (e *Engine) forgetEWSRefusal(name string) {
	acct, c := e.mailAccount(name)
	ews.Forget(ewsFingerprint(acct))
	if c.LoginRefused != "" {
		c.LoginRefused = ""
		_ = e.store.SaveMailConf(acct.Name, c)
	}
}

// AddEWSAccount заводит ящик Exchange своего сервера. Вход проверяется
// один раз сразу: отказ не сохраняет ящик, а повторную попытку делает
// человек.
func (e *Engine) AddEWSAccount(email, login, password, url, auth, purpose string) error {
	email = strings.TrimSpace(strings.ToLower(email))
	login = strings.TrimSpace(login)
	url = strings.TrimSpace(url)
	if email == "" || password == "" {
		return fmt.Errorf("нужны адрес и пароль")
	}
	if url == "" {
		return fmt.Errorf("нужен адрес EWS — обычно https://<сервер>/EWS/Exchange.asmx")
	}
	if login == "" {
		login = email
	}
	if auth != store.EWSAuthBasic {
		auth = store.EWSAuthNTLM
	}
	list, err := e.store.Accounts()
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.Email == email {
			return fmt.Errorf("ящик %s уже добавлен", email)
		}
	}
	conf := config.Mail{Name: email, Auth: config.AuthEWS, EWSURL: url, EWSAuth: auth, Username: login, Password: password}
	if err := e.RequireMailSource(email); err != nil {
		return err
	}
	ews.Forget(ewsFingerprint(conf)) // человек ввёл пароль сам — одна попытка
	sess, err := mail.DialEWS(conf, ews.Options{Account: email, Cache: ewsStoreCache{e.store}, BeforeRequest: func() error { return e.RequireMailSource(email) }})
	if err != nil {
		return fmt.Errorf("не удалось войти: %w", err)
	}
	sess.Close()

	acct := &store.Account{Name: email, Email: email, Password: password, Kind: store.AccountKindEWS,
		EWSURL: url, EWSAuth: auth, Login: login}
	if err := e.store.SaveAccounts(append(list, acct)); err != nil {
		return err
	}
	c := e.store.MailConf(email)
	c.Auth = store.AuthEWS
	c.EWSURL, c.EWSAuth, c.Username = url, auth, login
	if purpose == store.PurposeWork || purpose == store.PurposePersonal {
		c.Purpose = purpose
	}
	if err := e.store.SaveMailConf(email, c); err != nil {
		return err
	}
	e.TriggerPoll()
	return nil
}

// ewsStoreCache — номера писем Exchange в базе Сёмы.
type ewsStoreCache struct{ st *store.Store }

func (c ewsStoreCache) LoadFolder(account, folder string) (ews.FolderState, []ews.Item, error) {
	st, items, err := c.st.EWSFolderLoad(account, folder)
	if err != nil {
		return ews.FolderState{}, nil, err
	}
	out := make([]ews.Item, len(items))
	for i, it := range items {
		out[i] = ews.Item{ID: it.ID, Kind: it.Kind, UID: it.UID, Received: it.Received, Read: it.Seen,
			Flagged: it.Flagged, Draft: it.Draft, MessageID: it.MessageID, Size: it.Size}
	}
	return ews.FolderState{Validity: st.Validity, Next: st.Next, Sync: st.Sync}, out, nil
}

func (c ewsStoreCache) SaveFolder(account, folder string, st ews.FolderState, upsert []ews.Item, drop []string) error {
	return c.st.EWSFolderSave(account, folder, store.EWSFolder{Validity: st.Validity, Next: st.Next, Sync: st.Sync},
		toStoreItems(upsert), drop)
}

func (c ewsStoreCache) UpdateItems(account, folder string, update []ews.Item, drop []string) error {
	return c.st.EWSItemsUpdate(account, folder, toStoreItems(update), drop)
}

func (c ewsStoreCache) ResetFolder(account, folder string) error {
	return c.st.EWSFolderReset(account, folder)
}

func toStoreItems(items []ews.Item) []store.EWSItem {
	out := make([]store.EWSItem, len(items))
	for i, it := range items {
		out[i] = store.EWSItem{ID: it.ID, Kind: it.Kind, UID: it.UID, Received: it.Received, Seen: it.Read,
			Flagged: it.Flagged, Draft: it.Draft, MessageID: it.MessageID, Size: it.Size}
	}
	return out
}
