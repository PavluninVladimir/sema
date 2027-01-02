package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MailLink is local metadata. A revoked or replaced pairing cannot use a
// previous grant, but its Desk route stays remote until explicitly returned.
type MailLink struct {
	Account, Peer, Identity, Cursor, LastSync string
	Fields                                    []string
	Previous                                  SourceRoute
	Grant, Bound                              bool
}

func (s *Store) MailLinks() ([]MailLink, error) {
	rows, err := s.db.Query(`SELECT c.account,c.peer,c.identity,c.contents,c.previous,c.grant_side,c.cursor,c.synced,
 EXISTS(SELECT 1 FROM federation_nodes n WHERE n.id=c.peer AND n.token=c.binding AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1)
 FROM mail_control c ORDER BY c.account,c.peer`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailLink
	for rows.Next() {
		var l MailLink
		var prev, contents string
		if err = rows.Scan(&l.Account, &l.Peer, &l.Identity, &contents, &prev, &l.Grant, &l.Cursor, &l.LastSync, &l.Bound); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(prev), &l.Previous); err != nil {
			return nil, err
		}
		l.Fields = strings.Split(contents, ",")
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) SaveMailLinks(links []MailLink) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.saveMailLinksTx(tx, links); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		s.touch(ScreenIntegrations, "settings:devices", ScreenInbox)
	}
	return err
}

func (s *Store) saveMailLinksTx(tx *sql.Tx, links []MailLink) error {
	var err error
	for _, l := range links {
		contents := strings.Join(l.Fields, ",")
		if l.Account == "" || l.Identity == "" || l.Grant == s.IsSourceDesk() || (contents != "headers" && contents != "headers,body") {
			return ErrFederation
		}
		if !l.Grant {
			if l.Previous.Kind != "mail" || l.Previous.ID != l.Account || strings.HasPrefix(l.Previous.Executor, "agent:") {
				return ErrFederation
			}
			var executor, mode, fields string
			if err = tx.QueryRow(`SELECT COALESCE((SELECT executor FROM source_routes WHERE kind='mail' AND resource=?),'local'),
 COALESCE((SELECT mode FROM source_routes WHERE kind='mail' AND resource=?),'query'),
 COALESCE((SELECT fields FROM source_routes WHERE kind='mail' AND resource=?),'null')`, l.Account, l.Account, l.Account).Scan(&executor, &mode, &fields); err != nil {
				return err
			}
			old, _ := json.Marshal(l.Previous.Fields)
			if executor != l.Previous.Executor || mode != l.Previous.Mode || fields != string(old) {
				return errors.New("назначение ящика изменилось")
			}
			if err = saveSourceRoute(tx, SourceRoute{Kind: "mail", ID: l.Account, Executor: "server", Mode: "copy", Fields: l.Fields}); err != nil {
				return err
			}
		}
		prev, _ := json.Marshal(l.Previous)
		if !changed(tx.Exec(`INSERT INTO mail_control(account,peer,binding,grant_side,identity,contents,previous)
 SELECT ?,id,token,?,?,?,? FROM federation_nodes WHERE id=? AND token<>'' AND revoked=0 AND local_ok=1 AND remote_ok=1
 ON CONFLICT(account,peer) DO UPDATE SET binding=excluded.binding,identity=excluded.identity,contents=excluded.contents WHERE mail_control.grant_side=1 AND excluded.grant_side=1`, l.Account, l.Grant, l.Identity, contents, string(prev), l.Peer)) {
			return ErrFederation
		}
	}
	return nil
}

func (s *Store) RemoveMailLink(l MailLink) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !changed(tx.Exec("DELETE FROM mail_control WHERE account=? AND peer=? AND grant_side=?", l.Account, l.Peer, l.Grant)) {
		return ErrFederation
	}
	if !l.Grant {
		if l.Previous.Kind != "mail" || l.Previous.ID != l.Account {
			return ErrFederation
		}
		if err = saveSourceRoute(tx, l.Previous); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		s.touch(ScreenIntegrations, "settings:devices", ScreenInbox)
	}
	return err
}

func (s *Store) AdvanceMailCopy(l MailLink, next string) error {
	if !changed(s.db.Exec(`UPDATE mail_control SET cursor=?,synced=? WHERE account=? AND peer=? AND cursor=? AND grant_side=0 AND binding=(SELECT token FROM federation_nodes WHERE id=? AND revoked=0)`, next, time.Now().UTC().Format(time.RFC3339), l.Account, l.Peer, l.Cursor, l.Peer)) {
		return ErrFederation
	}
	return nil
}
