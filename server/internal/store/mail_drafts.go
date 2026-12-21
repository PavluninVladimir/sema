package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const mailDraftSchema = `
CREATE TABLE IF NOT EXISTS mail_drafts (
	id TEXT PRIMARY KEY,
	account TEXT NOT NULL,
	subject TEXT NOT NULL,
	payload BLOB NOT NULL,
	revision INTEGER NOT NULL,
	state TEXT NOT NULL,
	message_id TEXT NOT NULL DEFAULT '',
	copy_state TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mail_drafts_state ON mail_drafts(state, updated_at DESC);
`

const (
	MailDraftEditing = "editing"
	MailDraftSending = "sending"
	MailDraftUnknown = "unknown"
	MailDraftSent    = "sent"
)

var ErrMailDraftChanged = errors.New("черновик обновился в другом запросе, откройте его заново")

type MailDraftFile struct {
	Name string
	Data []byte
}

type MailDraftContent struct {
	To, Cc, Bcc, Text string
	Format            string `json:",omitempty"`
	Signature         string `json:",omitempty"`
	InReplyTo         string
	References        []string
	SentAt            time.Time
	Files             []MailDraftFile
}

type MailDraft struct {
	ID, Account, Subject, State, MessageID, Detail, CopyState string
	Revision                                                  int64
	UpdatedAt                                                 time.Time
	Content                                                   MailDraftContent
}

func (s *Store) MailDraft(id string) (MailDraft, error) {
	var d MailDraft
	var data []byte
	var updated string
	err := s.db.QueryRow(`SELECT id, account, subject, revision, state, message_id, detail, copy_state, updated_at, payload
		FROM mail_drafts WHERE id=?`, id).Scan(&d.ID, &d.Account, &d.Subject, &d.Revision,
		&d.State, &d.MessageID, &d.Detail, &d.CopyState, &updated, &data)
	if err != nil {
		return d, err
	}
	d.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(data, &d.Content)
}

func (s *Store) MailDrafts(sent bool, limit int) ([]MailDraft, error) {
	op := "!="
	if sent {
		op = "="
	}
	rows, err := s.db.Query(`SELECT id, account, subject, state, detail
		FROM mail_drafts WHERE state `+op+` ? ORDER BY updated_at DESC LIMIT ?`, MailDraftSent, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailDraft
	for rows.Next() {
		var d MailDraft
		if err := rows.Scan(&d.ID, &d.Account, &d.Subject, &d.State, &d.Detail); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SaveMailDraft сравнивает ревизию и одновременно сохраняет весь снимок формы.
// Если передан Message-ID, эта же запись резервирует единственную попытку SMTP.
func (s *Store) SaveMailDraft(d MailDraft, messageID string) error {
	payload, err := json.Marshal(d.Content)
	if err != nil {
		return err
	}
	state := MailDraftEditing
	if messageID != "" {
		state = MailDraftSending
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if d.Revision == 0 {
		return mailDraftResult(s.db.Exec(`INSERT INTO mail_drafts
			(id, account, subject, payload, revision, state, message_id, updated_at)
			VALUES (?, ?, ?, ?, 1, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
			d.ID, d.Account, d.Subject, payload, state, messageID, at))
	}
	return mailDraftResult(s.db.Exec(`UPDATE mail_drafts SET account=?, subject=?, payload=?,
		revision=revision+1, state=?, message_id=?, detail='', updated_at=?
		WHERE id=? AND revision=? AND state=?`, d.Account, d.Subject, payload,
		state, messageID, at, d.ID, d.Revision, MailDraftEditing))
}

func (s *Store) FinishMailDraft(id string, revision int64, state, detail string) error {
	switch state {
	case MailDraftEditing, MailDraftUnknown, MailDraftSent:
	default:
		return fmt.Errorf("неизвестное состояние отправки %q", state)
	}
	messageID := "message_id"
	if state == MailDraftEditing {
		messageID = "''"
	}
	return mailDraftResult(s.db.Exec(`UPDATE mail_drafts SET state=?, detail=?,
		message_id=`+messageID+`, updated_at=? WHERE id=? AND revision=? AND state=?`,
		state, detail, time.Now().UTC().Format(time.RFC3339Nano), id, revision, MailDraftSending))
}

func (s *Store) DeleteMailDraft(id string, revision int64) error {
	return mailDraftResult(s.db.Exec(`DELETE FROM mail_drafts WHERE id=? AND revision=? AND state=?`,
		id, revision, MailDraftEditing))
}

func mailDraftResult(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err == nil && changed != 1 {
		return ErrMailDraftChanged
	}
	return err
}

// ClaimMailSentCopy перед APPEND защищает от дублей, если результат неизвестен.
func (s *Store) ClaimMailSentCopy(id string) error {
	return mailDraftResult(s.db.Exec(`UPDATE mail_drafts SET copy_state='started'
		WHERE id=? AND state=? AND copy_state=''`, id, MailDraftSent))
}

func (s *Store) ConfirmMailSentCopy(id string) error {
	return mailDraftResult(s.db.Exec(`UPDATE mail_drafts SET state=?, copy_state='saved', detail=''
		WHERE id=? AND state IN (?, ?, ?)`, MailDraftSent, id, MailDraftSent, MailDraftUnknown, MailDraftSending))
}
