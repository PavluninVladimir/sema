package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

const fullProfileGmailOwnershipSchema = `
CREATE TABLE IF NOT EXISTS full_profile_gmail_owned (
 account TEXT PRIMARY KEY NOT NULL, peer TEXT NOT NULL, binding TEXT NOT NULL,
 identity TEXT NOT NULL, removed INTEGER NOT NULL DEFAULT 0
);`

// AdoptFullProfileGmail принадлежит явному подтверждению состава на обеих
// сторонах. Старое разрешение репликации само не разрешает очистку ящика.
func (s *Store) AdoptFullProfileGmail(peer, binding string, links []MailLink) error {
	if s.IsSourceDesk() || peer == "" || binding == "" {
		return ErrFederation
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(fullProfileGmailOwnershipSchema); err != nil {
		return err
	}
	for _, link := range links {
		if !link.Grant || !link.Bound || link.Peer != peer {
			return ErrFederation
		}
		if !changed(tx.Exec(`INSERT INTO full_profile_gmail_owned(account,peer,binding,identity)
 SELECT c.account,c.peer,?,c.identity FROM mail_control c JOIN federation_nodes n ON n.id=c.peer
 WHERE c.account=? AND c.peer=? AND c.identity=? AND c.grant_side=1 AND c.binding=n.token
 AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1
 ON CONFLICT(account) DO UPDATE SET account=excluded.account
 WHERE full_profile_gmail_owned.peer=excluded.peer AND full_profile_gmail_owned.binding=excluded.binding
 AND full_profile_gmail_owned.identity=excluded.identity AND full_profile_gmail_owned.removed=0`,
			binding, link.Account, peer, link.Identity)) {
			return ErrFullProfileOwnership
		}
	}
	return tx.Commit()
}

type profileGmailMessage struct {
	id   int64
	item mailReplicaItem
}

func profileGmailMessages(tx *sql.Tx, account string) ([]profileGmailMessage, error) {
	rows, err := tx.Query(`SELECT m.id,m.message_id,CAST(m.date AS TEXT),m.from_addr,m.from_name,m.subject,
 m.in_reply_to,m.refs,m.reply_to,m.to_addrs,m.cc_addrs,COALESCE(b.text,''),COALESCE(b.html,''),b.message_id IS NOT NULL
 FROM messages m LEFT JOIN message_bodies b ON b.message_id=m.id WHERE m.account=? ORDER BY m.id`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []profileGmailMessage
	for rows.Next() {
		var m profileGmailMessage
		var header mailReplicaHeader
		var body mailReplicaBody
		var hasBody bool
		if err := rows.Scan(&m.id, &m.item.MessageID, &m.item.Date, &header.FromAddr, &header.FromName, &header.Subject,
			&header.InReplyTo, &header.Refs, &header.ReplyTo, &header.To, &header.Cc, &body.Text, &body.HTML, &hasBody); err != nil {
			return nil, err
		}
		m.item.Header = &header
		m.item.Date = fmtTime(parseTime(m.item.Date))
		if hasBody {
			m.item.Body = &body
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func profileGmailProof(messages []profileGmailMessage, identity string, out map[string]string) {
	for _, m := range messages {
		item := m.item
		body := item.Body
		item.Body = nil
		key := "mail-proof/" + identity + "/" + mailReplicaDigest([]byte(item.MessageID))
		header, _ := json.Marshal(item)
		out[key] = mailReplicaDigest(header)
		if body != nil {
			raw, _ := json.Marshal(body)
			out[key+"/body"] = mailReplicaDigest(raw)
		}
	}
}

type profileGmailFile struct {
	sha, path string
	size      int64
}

func profileGmailFiles(tx *sql.Tx, account string) ([]profileGmailFile, error) {
	rows, err := tx.Query(`SELECT DISTINCT a.sha256,a.path,a.size FROM attachments a
 WHERE EXISTS(SELECT 1 FROM messages m WHERE m.id=a.message_id AND m.account=?)
 OR EXISTS(SELECT 1 FROM file_sources f JOIN messages m ON CAST(m.id AS TEXT)=f.ref AND m.account=f.account
 WHERE f.kind='mail' AND f.file_id=a.id AND m.account=?)`, account, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []profileGmailFile
	for rows.Next() {
		var file profileGmailFile
		if err := rows.Scan(&file.sha, &file.path, &file.size); err != nil {
			return nil, err
		}
		if !fullProfileFileKey(file.sha) {
			return nil, ErrFullProfileOwnership
		}
		out = append(out, file)
	}
	return out, rows.Err()
}

func (s *Store) FullProfileGmailProof(links []MailLink, directory string) (map[string]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	proof := make(map[string]string)
	for _, link := range links {
		messages, err := profileGmailMessages(tx, link.Account)
		if err != nil {
			return nil, err
		}
		profileGmailProof(messages, link.Identity, proof)
		files, err := profileGmailFiles(tx, link.Account)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if _, err := readProfileFile(directory, file.sha, file.path, file.size); err != nil {
				return nil, err
			}
			proof["mail-proof/file/"+file.sha] = file.sha
		}
	}
	return proof, nil
}

type profileGmailCleanup struct {
	account  string
	messages []profileGmailMessage
	files    []profileGmailFile
}

func profileGmailCleanupPlan(tx *sql.Tx, owner profileCopyOwner, expected map[string]string) ([]profileGmailCleanup, error) {
	if _, err := tx.Exec(fullProfileGmailOwnershipSchema); err != nil {
		return nil, err
	}
	var unapproved bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mail_return_pause p JOIN federation_nodes n ON n.id=p.peer AND p.binding=n.token
 WHERE p.peer=? AND NOT EXISTS(SELECT 1 FROM full_profile_gmail_owned g
 WHERE g.account=p.account AND g.peer=p.peer AND g.binding=? AND g.identity=p.identity))`, owner.peer, owner.binding).Scan(&unapproved); err != nil {
		return nil, err
	}
	if unapproved {
		return nil, ErrFullProfileOwnership
	}
	rows, err := tx.Query(`SELECT g.account,g.identity,EXISTS(SELECT 1 FROM mail_return_pause p
 JOIN federation_nodes n ON n.id=p.peer AND p.binding=n.token
 WHERE p.account=g.account AND p.peer=g.peer AND p.identity=g.identity AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1)
 FROM full_profile_gmail_owned g WHERE g.peer=? AND g.binding=? AND g.removed=0 ORDER BY g.account`, owner.peer, owner.binding)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var plan []profileGmailCleanup
	for rows.Next() {
		var item profileGmailCleanup
		var identity string
		var paused bool
		if err := rows.Scan(&item.account, &identity, &paused); err != nil {
			return nil, err
		}
		if !paused {
			return nil, ErrFullProfileOwnership
		}
		if item.messages, err = profileGmailMessages(tx, item.account); err != nil {
			return nil, err
		}
		proof := make(map[string]string)
		profileGmailProof(item.messages, identity, proof)
		for key, digest := range proof {
			if expected[key] != digest {
				return nil, ErrFullProfileOwnership
			}
		}
		if item.files, err = profileGmailFiles(tx, item.account); err != nil {
			return nil, err
		}
		for _, file := range item.files {
			if expected["mail-proof/file/"+file.sha] != file.sha {
				return nil, ErrFullProfileOwnership
			}
		}
		plan = append(plan, item)
	}
	return plan, rows.Err()
}

func (s *Store) applyProfileGmailCleanup(tx *sql.Tx, owner profileCopyOwner, plan []profileGmailCleanup, directory string) error {
	for _, item := range plan {
		for _, file := range item.files {
			var shared bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attachments a LEFT JOIN messages m ON m.id=a.message_id
 WHERE a.sha256=? AND (COALESCE(m.account,'') NOT IN ('',?) OR EXISTS(SELECT 1 FROM file_sources f
 WHERE f.file_id=a.id AND (f.kind<>'mail' OR f.account<>?))
 OR EXISTS(SELECT 1 FROM project_files p WHERE p.file_id=a.id)
 OR EXISTS(SELECT 1 FROM file_shares f WHERE f.file=a.id)))`,
				file.sha, item.account, item.account).Scan(&shared); err != nil {
				return err
			}
			if shared {
				// Сам файл и другие источники принадлежат также серверным записям.
				if _, err := tx.Exec(`UPDATE attachments SET message_id=0
 WHERE sha256=? AND message_id IN (SELECT id FROM messages WHERE account=?)`, file.sha, item.account); err != nil {
					return err
				}
				continue
			}
			if _, err := readProfileFile(directory, file.sha, "", file.size); err != nil {
				return err
			}
			if err := s.applyProfileGroupTx(tx, "file/"+file.sha, fullProfileDeleted, directory); err != nil {
				return err
			}
			if !changed(tx.Exec(`INSERT INTO full_profile_ownership(group_key,peer,binding,mixed,own_blob,removed)
 VALUES(?,?,?,0,1,2) ON CONFLICT(group_key) DO UPDATE SET removed=2,own_blob=1
 WHERE full_profile_ownership.peer=excluded.peer AND full_profile_ownership.binding=excluded.binding`,
				"file/"+file.sha, owner.peer, owner.binding)) {
				return ErrFullProfileOwnership
			}
		}
		if _, err := tx.Exec("DELETE FROM file_sources WHERE kind='mail' AND account=?", item.account); err != nil {
			return err
		}
		for _, msg := range item.messages {
			var linked bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM project_mail WHERE message_id=?)", msg.id).Scan(&linked); err != nil {
				return err
			}
			if linked {
				return ErrFullProfileOwnership
			}
			for _, q := range []string{
				"DELETE FROM message_bodies WHERE message_id=?",
				"DELETE FROM message_translations WHERE message_id=?",
				"DELETE FROM messages_fts WHERE rowid=?",
				"DELETE FROM embeddings WHERE message_id=?",
				"DELETE FROM mail_purged WHERE message_id=?",
				"DELETE FROM messages WHERE id=?",
			} {
				if _, err := tx.Exec(q, msg.id); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec("DELETE FROM secrets WHERE name=? AND kind=? AND created_by=?",
			AccountSecretName(item.account), "пароль", SecretByCore); err != nil {
			return err
		}
		if !changed(tx.Exec("UPDATE full_profile_gmail_owned SET removed=1 WHERE account=? AND peer=? AND binding=?",
			item.account, owner.peer, owner.binding)) {
			return ErrFullProfileOwnership
		}
	}
	return nil
}

func IsFullProfileCleanupProof(name string) bool {
	return strings.HasPrefix(name, "mail-proof/") || strings.HasPrefix(name, "personal-proof/")
}
