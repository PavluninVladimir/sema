package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const mailReturnSchema = `
CREATE TABLE IF NOT EXISTS mail_return_pause (
 account TEXT PRIMARY KEY NOT NULL, peer TEXT NOT NULL, binding TEXT NOT NULL, identity TEXT NOT NULL
);`

// MailReturnPaused сохраняет паузу загрузки после перезапуска, отзыва прав
// или потери ответа. Обычная смена маршрута её не снимает.
func (s *Store) MailReturnPaused(account string) (bool, error) {
	var paused bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM mail_return_pause WHERE account=?)", account).Scan(&paused)
	return paused, err
}

// PauseReturnedMailLinks останавливает загрузку только у ящиков с действующим
// разрешением этой пары. Проверка всех разрешений и пауза атомарны.
func (s *Store) PauseReturnedMailLinks(peer string, links []MailLink) error {
	if s.IsSourceDesk() || peer == "" {
		return ErrFederation
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, link := range links {
		if !link.Grant || link.Account == "" || link.Identity == "" || link.Peer != peer {
			return ErrFederation
		}
		if !changed(tx.Exec(`INSERT INTO mail_return_pause(account,peer,binding,identity)
SELECT c.account,c.peer,c.binding,c.identity FROM mail_control c JOIN federation_nodes n ON n.id=c.peer
WHERE c.account=? AND c.peer=? AND c.identity=? AND c.grant_side=1 AND c.binding=n.token
 AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1
ON CONFLICT(account) DO UPDATE SET account=excluded.account
WHERE mail_return_pause.peer=excluded.peer AND mail_return_pause.binding=excluded.binding
 AND mail_return_pause.identity=excluded.identity`, link.Account, peer, link.Identity)) {
			return ErrFederation
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.touch(ScreenIntegrations, "settings:devices", ScreenInbox)
	return nil
}

// PauseBelongsToMailLink оставляет последнюю выдачу копии доступной только
// ранее подтверждённому получателю, к которому возвращается загрузка.
func (s *Store) PauseBelongsToMailLink(link MailLink) (bool, error) {
	var match bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM mail_return_pause p JOIN federation_nodes n ON n.id=p.peer
 WHERE p.account=? AND p.peer=? AND p.identity=? AND p.binding=n.token AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1)`,
		link.Account, link.Peer, link.Identity).Scan(&match)
	return match, err
}

// RestoreReturnedMailLinks вызывается после подтверждения паузы и сохранения
// финальной копии. Восстанавливаем прежние маршруты одной транзакцией.
func (s *Store) RestoreReturnedMailLinks(peer string, links []MailLink) error {
	if !s.IsSourceDesk() || peer == "" {
		return ErrFederation
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, link := range links {
		if link.Grant || link.Account == "" || link.Identity == "" || link.Peer != peer {
			return ErrFederation
		}
		var previous, fields string
		err := tx.QueryRow(`SELECT c.previous,c.contents FROM mail_control c JOIN federation_nodes n ON n.id=c.peer
 WHERE c.account=? AND c.peer=? AND c.identity=? AND c.grant_side=0 AND c.binding=n.token
 AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1`, link.Account, peer, link.Identity).Scan(&previous, &fields)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrFederation
		}
		if err != nil {
			return err
		}
		var route SourceRoute
		if json.Unmarshal([]byte(previous), &route) != nil || route.Kind != "mail" ||
			route.ID != link.Account || route.Executor != "local" {
			return ErrFederation
		}
		currentFields, _ := json.Marshal(strings.Split(fields, ","))
		var current bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM source_routes
 WHERE kind='mail' AND resource=? AND executor='server' AND mode='copy' AND fields=?)`,
			link.Account, string(currentFields)).Scan(&current); err != nil {
			return err
		}
		if !current || !changed(tx.Exec("DELETE FROM mail_control WHERE account=? AND peer=? AND grant_side=0", link.Account, peer)) {
			return ErrFederation
		}
		if err := saveSourceRoute(tx, route); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.touch(ScreenIntegrations, "settings:devices", ScreenInbox)
	return nil
}
