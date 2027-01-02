package store

import (
	"encoding/json"
	"strings"
	"time"
)

// ImportGmailControl вызывается после проверки входа в Gmail. Пароль остаётся
// только в хранилище сервера. Ящик и право на копию появляются одновременно.
func (s *Store) ImportGmailControl(conf MailConf, grant MailLink) error {
	email := conf.Username
	if s.IsSourceDesk() || s.box == nil || !grant.Grant || grant.Account != email || email == "" ||
		email != strings.ToLower(strings.TrimSpace(email)) || conf.Auth != AuthAppPassword ||
		conf.Host != "imap.gmail.com" || conf.Port != 993 || strings.TrimSpace(conf.Password) == "" ||
		conf.Connected == "" || conf.Secret != "" || conf.ClientID != "" || conf.SMTPSecret != "" || conf.EWSURL != "" {
		return ErrFederation
	}
	sealed, err := s.box.Seal(conf.Password)
	if err != nil {
		return err
	}
	conf.Password = ""
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	acct := &Account{Name: email, Email: email, Host: conf.Host, Port: conf.Port}
	// INSERT без замены защищает существующий секрет, даже если его ящик уже удалили.
	_, err = tx.Exec("INSERT INTO secrets(name,kind,value,note,created,created_by) VALUES(?,?,?,?,?,?)",
		AccountSecretName(email), "пароль", sealed, accountSecretNote(acct), time.Now().Format(time.RFC3339), SecretByCore)
	if err != nil {
		return err
	}
	var conflict bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mail_control WHERE account=? COLLATE NOCASE)
 OR EXISTS(SELECT 1 FROM source_routes WHERE kind='mail' AND resource=? COLLATE NOCASE AND executor NOT IN ('local','auto','server'))`, email, email).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return ErrFederation
	}
	var oldAccounts, oldConfigs string
	if err = tx.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key=?),'[]'),COALESCE((SELECT value FROM settings WHERE key=?),'{}')`, accountsKey, mailConfKey).Scan(&oldAccounts, &oldConfigs); err != nil {
		return err
	}
	var accounts []json.RawMessage
	var configs map[string]json.RawMessage
	if json.Unmarshal([]byte(oldAccounts), &accounts) != nil || json.Unmarshal([]byte(oldConfigs), &configs) != nil || configs == nil {
		return ErrFederation
	}
	for _, raw := range accounts {
		var a Account
		if json.Unmarshal(raw, &a) != nil || strings.EqualFold(a.Name, email) || strings.EqualFold(a.Email, email) {
			return ErrFederation
		}
	}
	for k, raw := range configs {
		var c MailConf
		if json.Unmarshal(raw, &c) != nil || strings.EqualFold(k, email) || strings.EqualFold(c.Username, email) {
			return ErrFederation
		}
	}
	a, err := json.Marshal(acct)
	if err != nil {
		return err
	}
	configs[email], err = json.Marshal(conf)
	if err != nil {
		return err
	}
	newAccounts, err := json.Marshal(append(accounts, a))
	if err != nil {
		return err
	}
	newConfigs, err := json.Marshal(configs)
	if err != nil {
		return err
	}
	if err = s.saveMailLinksTx(tx, []MailLink{grant}); err != nil {
		return err
	}
	if err = s.commitSettingChanges(tx, []SettingChange{
		{Key: accountsKey, Before: oldAccounts, After: string(newAccounts), secret: true, From: "mail.import"},
		{Key: mailConfKey, Before: oldConfigs, After: string(newConfigs), secret: true, From: "mail.import"},
	}, nil); err != nil {
		return err
	}
	s.touch(ScreenIntegrations, "settings:devices", ScreenInbox)
	return nil
}
