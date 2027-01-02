package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Two JSON/base64 envelopes fit under the 36 KiB transport budget.
const (
	mailReplicaChunk      = 18 * 1024
	mailReplicaPage       = 26 * 1024
	mailReplicaMaxMessage = 32 * 1024 * 1024
)

var ErrMailReplicaAttachments = errors.New("копирование вложений пока недоступно")

const mailReplicaSchema = `
CREATE TABLE IF NOT EXISTS mail_replica_changes(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, message INTEGER NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS mail_replica_identity(id TEXT PRIMARY KEY NOT NULL);
INSERT INTO mail_replica_identity(id) SELECT lower(hex(randomblob(16))) WHERE NOT EXISTS(SELECT 1 FROM mail_replica_identity);
CREATE TABLE IF NOT EXISTS mail_replica_pending(
 account TEXT NOT NULL, stream TEXT NOT NULL, seq INTEGER NOT NULL, digest TEXT NOT NULL,
 offset INTEGER NOT NULL, chunk BLOB NOT NULL,
 PRIMARY KEY(account,offset));
CREATE TABLE IF NOT EXISTS mail_replica_applied(
 account TEXT NOT NULL, stream TEXT NOT NULL, message TEXT NOT NULL, seq INTEGER NOT NULL,
 PRIMARY KEY(account,stream,message));
CREATE INDEX IF NOT EXISTS mail_replica_applied_seq ON mail_replica_applied(account,stream,seq);
CREATE TRIGGER IF NOT EXISTS mail_replica_msg_insert AFTER INSERT ON messages BEGIN
 DELETE FROM mail_replica_changes WHERE message=new.id;
 INSERT INTO mail_replica_changes(message) VALUES (new.id);
END;
CREATE TRIGGER IF NOT EXISTS mail_replica_msg_update AFTER UPDATE OF account,date,status,direction,from_addr,from_name,subject,in_reply_to,refs,reply_to,to_addrs,cc_addrs ON messages
WHEN new.account<>old.account OR new.date<>old.date OR new.status<>old.status OR new.direction<>old.direction
 OR new.from_addr<>old.from_addr OR new.from_name<>old.from_name OR new.subject<>old.subject
 OR new.in_reply_to<>old.in_reply_to OR new.refs<>old.refs OR new.reply_to<>old.reply_to
 OR new.to_addrs<>old.to_addrs OR new.cc_addrs<>old.cc_addrs BEGIN
 DELETE FROM mail_replica_changes WHERE message=new.id;
 INSERT INTO mail_replica_changes(message) VALUES (new.id);
END;
CREATE TRIGGER IF NOT EXISTS mail_replica_msg_delete AFTER DELETE ON messages BEGIN
 DELETE FROM mail_replica_changes WHERE message=old.id;
END;
CREATE TRIGGER IF NOT EXISTS mail_replica_body_insert AFTER INSERT ON message_bodies BEGIN
 DELETE FROM mail_replica_changes WHERE message=new.message_id;
 INSERT INTO mail_replica_changes(message) VALUES (new.message_id);
END;
CREATE TRIGGER IF NOT EXISTS mail_replica_body_update AFTER UPDATE OF text,html ON message_bodies BEGIN
 DELETE FROM mail_replica_changes WHERE message=new.message_id;
 INSERT INTO mail_replica_changes(message) VALUES (new.message_id);
END;
INSERT OR IGNORE INTO mail_replica_changes(message) SELECT id FROM messages ORDER BY id;
`

func (s *Store) ensureMailReplica() error {
	var exists bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_replica_applied')").Scan(&exists); err != nil || exists {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(mailReplicaSchema); err != nil {
		return err
	}
	return tx.Commit()
}

type mailReplicaFields struct{ Headers, Body bool }

func checkedMailReplicaFields(account string, fields []string) (mailReplicaFields, error) {
	out := mailReplicaFields{}
	if err := (SourceRoute{Kind: "mail", ID: account, Executor: "local", Mode: "copy", Fields: fields}).validate(); err != nil {
		return out, err
	}
	for _, f := range fields {
		switch f {
		case "headers":
			out.Headers = true
		case "body":
			out.Body = true
		case "attachments":
			return out, ErrMailReplicaAttachments
		}
	}
	return out, nil
}

type mailReplicaCursor struct {
	Scope  string `json:"scope"`
	After  int64  `json:"after"`
	Seq    int64  `json:"seq,omitempty"`
	Digest string `json:"digest,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type mailReplicaFrame struct {
	Version int    `json:"version"`
	Stream  string `json:"stream,omitempty"`
	Seq     int64  `json:"seq,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Total   int    `json:"total,omitempty"`
	Chunk   []byte `json:"chunk,omitempty"`
}

type mailReplicaItem struct {
	MessageID string             `json:"id"`
	Date      string             `json:"date"`
	Header    *mailReplicaHeader `json:"header,omitempty"`
	Body      *mailReplicaBody   `json:"body,omitempty"`
}

type mailReplicaHeader struct {
	FromAddr, FromName, Subject, InReplyTo, Refs, ReplyTo, To, Cc string
}

type mailReplicaBody struct{ Text, HTML string }

func mailReplicaDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func mailReplicaDecode(data []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("неверный формат копии почты")
	}
	return nil
}

// ExportMailReplica reads one fragment from the incoming mail of account.
// Repeat with next until the result is empty. The returned cursor is valid
// even when the page is empty and resumes at future inserts and body updates.
func (s *Store) ExportMailReplica(account string, fields []string, cursor string) ([]byte, string, error) {
	selected, err := checkedMailReplicaFields(account, fields)
	if err != nil {
		return nil, "", err
	}
	if err := s.ensureMailReplica(); err != nil {
		return nil, "", err
	}
	var identity string
	if err := s.db.QueryRow("SELECT id FROM mail_replica_identity").Scan(&identity); err != nil {
		return nil, "", err
	}
	scopeData, _ := json.Marshal([]any{identity, account, selected})
	scope := mailReplicaDigest(scopeData)
	position := mailReplicaCursor{Scope: scope}
	if cursor != "" {
		if len(cursor) > 1024 {
			return nil, "", errors.New("неверная позиция копии почты")
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || mailReplicaDecode(raw, &position) != nil || position.Scope != scope ||
			position.After < 0 || position.Seq < 0 || position.Offset < 0 || position.Offset > mailReplicaMaxMessage {
			return nil, "", errors.New("неверная позиция копии почты")
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	var seq int64
	var item mailReplicaItem
	var header mailReplicaHeader
	var body mailReplicaBody
	var hasBody bool
	err = tx.QueryRow(`
SELECT c.seq,m.message_id,CAST(m.date AS TEXT),
 CASE WHEN ? THEN m.from_addr ELSE '' END, CASE WHEN ? THEN m.from_name ELSE '' END,
 CASE WHEN ? THEN m.subject ELSE '' END, CASE WHEN ? THEN m.in_reply_to ELSE '' END,
 CASE WHEN ? THEN m.refs ELSE '' END, CASE WHEN ? THEN m.reply_to ELSE '' END,
 CASE WHEN ? THEN m.to_addrs ELSE '' END, CASE WHEN ? THEN m.cc_addrs ELSE '' END,
 COALESCE(b.text,''),COALESCE(b.html,''),b.message_id IS NOT NULL
FROM mail_replica_changes c JOIN messages m ON m.id=c.message
LEFT JOIN message_bodies b ON ? AND b.message_id=m.id
WHERE c.seq>? AND m.account=? AND m.direction<>'out' AND m.status IN (?,?,?)
ORDER BY c.seq LIMIT 1`,
		selected.Headers, selected.Headers, selected.Headers, selected.Headers, selected.Headers, selected.Headers, selected.Headers, selected.Headers,
		selected.Body, position.After, account, StatusInboxOK, StatusPending, StatusHam).Scan(
		&seq, &item.MessageID, &item.Date, &header.FromAddr, &header.FromName, &header.Subject, &header.InReplyTo,
		&header.Refs, &header.ReplyTo, &header.To, &header.Cc, &body.Text, &body.HTML, &hasBody)
	if errors.Is(err, sql.ErrNoRows) {
		var latest int64
		if err := tx.QueryRow("SELECT COALESCE(MAX(seq),0) FROM mail_replica_changes").Scan(&latest); err != nil {
			return nil, "", err
		}
		raw, _ := json.Marshal(mailReplicaCursor{Scope: scope, After: max(latest, position.After)})
		return nil, base64.RawURLEncoding.EncodeToString(raw), nil
	}
	if err != nil {
		return nil, "", err
	}
	if selected.Headers {
		item.Header = &header
	}
	if hasBody {
		item.Body = &body
	}
	item.Date = fmtTime(parseTime(item.Date))
	encoded, err := json.Marshal(item)
	if err != nil {
		return nil, "", err
	}
	if len(encoded) > mailReplicaMaxMessage {
		return nil, "", errors.New("письмо превышает предел размера копии")
	}
	digest := mailReplicaDigest(encoded)
	offset := 0
	if position.Seq == seq && position.Digest == digest && position.Offset < len(encoded) {
		offset = position.Offset
	}
	end := min(len(encoded), offset+mailReplicaChunk)
	response, err := json.Marshal(mailReplicaFrame{Version: 1, Stream: scope, Seq: seq, Digest: digest, Offset: offset, Total: len(encoded), Chunk: encoded[offset:end]})
	if err != nil || len(response) > mailReplicaPage {
		return nil, "", errors.New("неверный размер страницы копии почты")
	}
	next := mailReplicaCursor{Scope: scope, After: position.After, Seq: seq, Digest: digest, Offset: end}
	if end == len(encoded) {
		next = mailReplicaCursor{Scope: scope, After: seq}
	}
	raw, _ := json.Marshal(next)
	return response, base64.RawURLEncoding.EncodeToString(raw), nil
}

func (s *Store) ApplyMailReplica(account string, fields []string, data []byte) error {
	selected, err := checkedMailReplicaFields(account, fields)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	var frame mailReplicaFrame
	if len(data) > mailReplicaPage || mailReplicaDecode(data, &frame) != nil || frame.Version != 1 || frame.Seq <= 0 ||
		len(frame.Stream) != sha256.Size*2 || len(frame.Digest) != sha256.Size*2 || frame.Offset < 0 || len(frame.Chunk) == 0 || len(frame.Chunk) > mailReplicaChunk ||
		frame.Total <= 0 || frame.Total > mailReplicaMaxMessage || frame.Offset >= frame.Total ||
		frame.Offset%mailReplicaChunk != 0 || len(frame.Chunk) != min(mailReplicaChunk, frame.Total-frame.Offset) {
		return errors.New("неверная страница копии почты")
	}
	if err := s.ensureMailReplica(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := s.applyMailReplicaFrame(tx, account, selected, frame)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if id > 0 {
		s.touch(ScreenInbox, ScreenMailbox(account))
	}
	return nil
}

func validMailReplicaID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 8192 && !strings.ContainsAny(id, "\x00\r\n")
}
