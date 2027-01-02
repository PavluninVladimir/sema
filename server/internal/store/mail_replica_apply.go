package store

import (
	"bytes"
	"database/sql"
	"errors"
)

func (s *Store) applyMailReplicaFrame(tx *sql.Tx, account string, selected mailReplicaFields, frame mailReplicaFrame) (int64, error) {
	var applied bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM mail_replica_applied WHERE account=? AND stream=? AND seq=?)", account, frame.Stream, frame.Seq).Scan(&applied); err != nil || applied {
		return 0, err
	}
	if frame.Offset == 0 {
		if _, err := tx.Exec(`DELETE FROM mail_replica_pending WHERE account=? AND (stream<>? OR seq<>? OR digest<>?)`, account, frame.Stream, frame.Seq, frame.Digest); err != nil {
			return 0, err
		}
	}
	var next int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(offset+length(chunk)),0) FROM mail_replica_pending WHERE account=? AND stream=? AND seq=? AND digest=?`, account, frame.Stream, frame.Seq, frame.Digest).Scan(&next); err != nil {
		return 0, err
	}
	if next > frame.Offset {
		var stored []byte
		if err := tx.QueryRow("SELECT chunk FROM mail_replica_pending WHERE account=? AND offset=?", account, frame.Offset).Scan(&stored); err != nil || !bytes.Equal(stored, frame.Chunk) {
			return 0, errors.New("фрагмент копии почты не совпал")
		}
		return 0, nil
	}
	if next != frame.Offset {
		return 0, errors.New("пропущен фрагмент копии почты")
	}
	if _, err := tx.Exec(`INSERT INTO mail_replica_pending(account,stream,seq,digest,offset,chunk) VALUES(?,?,?,?,?,?)`, account, frame.Stream, frame.Seq, frame.Digest, frame.Offset, frame.Chunk); err != nil {
		return 0, err
	}
	if frame.Offset+len(frame.Chunk) < frame.Total {
		return 0, nil
	}
	message, err := readMailReplicaChunks(tx, account, frame)
	if err != nil {
		return 0, err
	}
	var item mailReplicaItem
	if mailReplicaDecode(message, &item) != nil || !validMailReplicaID(item.MessageID) ||
		(item.Header != nil) != selected.Headers || item.Body != nil && !selected.Body ||
		fmtTime(parseTime(item.Date)) != item.Date {
		return 0, errors.New("письмо вне согласованного состава копии")
	}
	result, err := tx.Exec(`
INSERT INTO mail_replica_applied(account,stream,message,seq) VALUES (?,?,?,?)
ON CONFLICT(account,stream,message) DO UPDATE SET seq=excluded.seq WHERE excluded.seq>mail_replica_applied.seq`,
		account, frame.Stream, item.MessageID, frame.Seq)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec("DELETE FROM mail_replica_pending WHERE account=?", account); err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return 0, err
	}
	return mergeMailReplicaItem(tx, account, item)
}

func readMailReplicaChunks(tx *sql.Tx, account string, frame mailReplicaFrame) ([]byte, error) {
	rows, err := tx.Query("SELECT chunk FROM mail_replica_pending WHERE account=? ORDER BY offset", account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	message := make([]byte, 0, frame.Total)
	for rows.Next() {
		var chunk []byte
		if err := rows.Scan(&chunk); err != nil {
			return nil, err
		}
		message = append(message, chunk...)
		if len(message) > frame.Total {
			return nil, errors.New("неверный размер письма в копии")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(message) != frame.Total || mailReplicaDigest(message) != frame.Digest {
		return nil, errors.New("неверная контрольная сумма копии письма")
	}
	return message, nil
}

func mergeMailReplicaItem(tx *sql.Tx, account string, item mailReplicaItem) (int64, error) {
	_, err := tx.Exec(`INSERT INTO messages(account,message_id,uid,from_addr,date,status,direction)
VALUES (?, ?, 0, '', ?, ?, 'in') ON CONFLICT(message_id) DO NOTHING`, account, item.MessageID, fmtTime(parseTime(item.Date)), StatusInboxOK)
	if err != nil {
		return 0, err
	}
	var id int64
	var status string
	err = tx.QueryRow("SELECT id,status FROM messages WHERE message_id=? AND account=? AND direction<>'out'", item.MessageID, account).Scan(&id, &status)
	if errors.Is(err, sql.ErrNoRows) || status == StatusPurged {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if h := item.Header; h != nil {
		if _, err := tx.Exec(`UPDATE messages SET from_addr=?,from_name=?,subject=?,in_reply_to=?,refs=?,reply_to=?,to_addrs=?,cc_addrs=? WHERE id=?`,
			h.FromAddr, h.FromName, h.Subject, h.InReplyTo, h.Refs, h.ReplyTo, h.To, h.Cc, id); err != nil {
			return 0, err
		}
	}
	if b := item.Body; b != nil {
		if _, err := tx.Exec(`INSERT INTO message_bodies(message_id,text,html,fetched_at) VALUES (?,?,?,CURRENT_TIMESTAMP)
ON CONFLICT(message_id) DO UPDATE SET text=excluded.text,html=excluded.html,fetched_at=excluded.fetched_at
WHERE message_bodies.text<>excluded.text OR message_bodies.html<>excluded.html`, id, b.Text, b.HTML); err != nil {
			return 0, err
		}
		if preview := previewFromText(b.Text); preview != "" {
			if _, err := tx.Exec("UPDATE messages SET snippet=? WHERE id=? AND snippet=''", preview, id); err != nil {
				return 0, err
			}
		}
	}
	var subject, sender, text string
	if err := tx.QueryRow(`SELECT m.subject,m.from_addr||' '||m.from_name,COALESCE(b.text,m.snippet)
FROM messages m LEFT JOIN message_bodies b ON b.message_id=m.id WHERE m.id=?`, id).Scan(&subject, &sender, &text); err != nil {
		return 0, err
	}
	if _, err := tx.Exec("DELETE FROM messages_fts WHERE rowid=?", id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec("INSERT INTO messages_fts(rowid,subject,sender,body) VALUES(?,?,?,?)", id, subject, sender, clipRunes(text, 20000)); err != nil {
		return 0, err
	}
	return id, nil
}
