package store

// Переписка WeChat в чатах Сёмы. У собеседника WeChat, которого Сёма
// читает, — свой чат «WeChat · Имя», как у Telegram и MAX: пункт меню
// открывает ленту сообщений, а не настройки. Связь и курсор переноса живут
// здесь, а не в настройках: курсор двигается каждую минуту, и журнал
// настроек зарос бы служебными строками.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateWeChatChatLinks() error {
	_, err := s.db.Exec(`
 CREATE TABLE IF NOT EXISTS wechat_chat_links (
  account TEXT NOT NULL,
  peer TEXT NOT NULL,
  chat_id INTEGER NOT NULL,
  mirrored INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(account, peer)
 );
 CREATE INDEX IF NOT EXISTS idx_wechat_chat_links_chat ON wechat_chat_links(chat_id);
 `)
	return err
}

// WeChatChatLink — чат Сёмы собеседника и номер последнего перенесённого
// в него сообщения (wechat_messages.id).
func (s *Store) WeChatChatLink(ctx context.Context, account, peer string) (chatID, mirrored int64, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT chat_id, mirrored FROM wechat_chat_links WHERE account=? AND peer=?`,
		account, peer).Scan(&chatID, &mirrored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	return chatID, mirrored, err == nil, err
}

// LinkWeChatChat — привязать собеседника к чату Сёмы. Новый чат (прежний
// удалили) начинает перенос заново: курсор от старого чата ему не годится.
func (s *Store) LinkWeChatChat(ctx context.Context, account, peer string, chatID, mirrored int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO wechat_chat_links(account,peer,chat_id,mirrored) VALUES(?,?,?,?)
  ON CONFLICT(account,peer) DO UPDATE SET chat_id=excluded.chat_id, mirrored=excluded.mirrored`,
		account, peer, chatID, mirrored)
	return err
}

// SetWeChatMirrored — сообщения до этого номера уже в чате Сёмы.
func (s *Store) SetWeChatMirrored(ctx context.Context, account, peer string, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE wechat_chat_links SET mirrored=? WHERE account=? AND peer=? AND mirrored<?`,
		id, account, peer, id)
	return err
}

// WeChatPeerOfChat — собеседник WeChat, к которому привязан чат Сёмы.
func (s *Store) WeChatPeerOfChat(chatID int64) (account, peer string, ok bool) {
	err := s.db.QueryRow(`SELECT account, peer FROM wechat_chat_links WHERE chat_id=? LIMIT 1`, chatID).Scan(&account, &peer)
	return account, peer, err == nil
}

// WeChatLinkedChats — чаты Сёмы, привязанные к собеседникам этого аккаунта.
func (s *Store) WeChatLinkedChats(ctx context.Context, account string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT peer, chat_id FROM wechat_chat_links WHERE account=?`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var peer string
		var id int64
		if err := rows.Scan(&peer, &id); err != nil {
			return nil, err
		}
		out[peer] = id
	}
	return out, rows.Err()
}

// WeChatStored — сохранённое сообщение WeChat для ленты чата.
type WeChatStored struct {
	ID        int64
	MessageID string
	Sender    string
	Kind      int32
	Outgoing  bool
	Text      string
	At        time.Time
}

// WeChatMessagesAfter — сообщения собеседника после номера after, по
// порядку прихода. Текст обрезан до 4000 байт, как в прежней выписке.
func (s *Store) WeChatMessagesAfter(ctx context.Context, account, peer string, after int64, limit int) ([]WeChatStored, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, message_id, sender, kind, outgoing,
  COALESCE(CAST(substr(body,1,4000) AS TEXT),''), at FROM wechat_messages
  WHERE account=? AND peer=? AND id>? ORDER BY id LIMIT ?`, account, peer, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeChatStored
	for rows.Next() {
		var m WeChatStored
		var at string
		if err := rows.Scan(&m.ID, &m.MessageID, &m.Sender, &m.Kind, &m.Outgoing, &m.Text, &at); err != nil {
			return nil, err
		}
		m.At, _ = time.Parse(time.RFC3339, at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// WeChatHistoryStart — номер, после которого начинается последние n
// сообщений собеседника: столько истории переносится в новый чат.
func (s *Store) WeChatHistoryStart(ctx context.Context, account, peer string, n int) (int64, error) {
	if n <= 0 {
		var last sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT max(id) FROM wechat_messages WHERE account=? AND peer=?`,
			account, peer).Scan(&last)
		return last.Int64, err
	}
	var start sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM wechat_messages WHERE account=? AND peer=?
  ORDER BY id DESC LIMIT 1 OFFSET ?`, account, peer, n).Scan(&start)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return start.Int64, err
}

// WeChatSentFrom — чьей рукой ушло исходящее сообщение: номер операции
// отправки по серверному номеру. Пусто — отправлено не Сёмой (с телефона).
func (s *Store) WeChatSentFrom(ctx context.Context, account, serverID string) (string, bool, error) {
	if serverID == "" {
		return "", false, nil
	}
	var op sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT operation_id FROM wechat_outbox WHERE account=? AND server_id=? LIMIT 1`,
		account, serverID).Scan(&op)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return op.String, true, nil
}

// WeChatContactTitle — имя контакта, как его знает WeChat; пусто — неизвестно.
func (s *Store) WeChatContactTitle(ctx context.Context, account, peer string) string {
	var title string
	_ = s.db.QueryRowContext(ctx, `SELECT title FROM wechat_contacts WHERE account=? AND peer=?`, account, peer).Scan(&title)
	return title
}
