package tg

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/message/unpack"
	"github.com/gotd/td/tg"
)

// RandomIDProbe — что Telegram отвечает на повтор random_id. На этом
// держится сверка отправки в журнале операций (add-agent-harness, задача
// 2.6): повтор после обрыва идёт по новому соединению с тем же номером.
type RandomIDProbe struct {
	FirstID   int    // номер первого сообщения
	SecondID  int    // номер, который вернул повтор (тот же — Telegram узнал повтор)
	SecondErr string // ошибка повтора, например RANDOM_ID_DUPLICATE
}

// ProbeRandomID отправляет text пользователю @username дважды с одним
// random_id: первый раз по одному соединению, второй — по новому, как
// повтор после обрыва. Ручная проверка на живой учётке
// (`semacheck tg-rid`), только с разрешения владельца: сообщение уходит
// настоящему человеку, а если Telegram повтор не узнает — уходит дважды.
func (c *Client) ProbeRandomID(ctx context.Context, username, text string) (RandomIDProbe, error) {
	var out RandomIDProbe
	name := strings.TrimPrefix(strings.TrimSpace(username), "@")
	if name == "" || strings.TrimSpace(text) == "" {
		return out, fmt.Errorf("нужны имя получателя и текст")
	}
	rid := randomID()
	var peer tg.InputPeerClass
	send := func(ctx context.Context, cl *telegram.Client) (int, error) {
		api := cl.API()
		if peer == nil {
			res, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: name})
			if err != nil {
				return 0, err
			}
			for _, u := range res.Users {
				if user, ok := u.(*tg.User); ok {
					peer = &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}
					break
				}
			}
			if peer == nil {
				return 0, fmt.Errorf("@%s не найден среди пользователей", name)
			}
		}
		return unpack.MessageID(api.MessagesSendMessage(ctx, &tg.MessagesSendMessageRequest{Peer: peer, Message: text, RandomID: rid}))
	}
	if err := c.with(ctx, func(ctx context.Context, cl *telegram.Client) error {
		var err error
		out.FirstID, err = send(ctx, cl)
		return err
	}); err != nil {
		return out, err
	}
	if err := c.with(ctx, func(ctx context.Context, cl *telegram.Client) error {
		var err error
		out.SecondID, err = send(ctx, cl)
		return err
	}); err != nil {
		out.SecondErr = err.Error()
	}
	return out, nil
}
