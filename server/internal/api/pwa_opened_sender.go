package api

import (
	"context"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Открытое из удалённой папки письмо PWA не кладёт в кэш Desk.
// Для карточки достаточно адреса из заголовка, привязанного к ящику,
// папке, её поколению и UID. Письмо и ответ справочника здесь не хранятся.
type pwaOpenedSender struct {
	address string
	expires time.Time
}

func pwaLetterKey(source deskSourceKey, pos engine.MailPosition) deskMailKey {
	return deskMailKey{source: source, folder: pos.Folder, validity: pos.Validity, uid: pos.UID}
}

func (c *deskMailCache) rememberPWASender(k deskMailKey, address string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pwaSenders == nil {
		c.pwaSenders = make(map[deskMailKey]pwaOpenedSender)
	}
	var oldest deskMailKey
	var first time.Time
	for key, item := range c.pwaSenders {
		if !now.Before(item.expires) {
			delete(c.pwaSenders, key)
		} else if first.IsZero() || item.expires.Before(first) {
			oldest, first = key, item.expires
		}
	}
	if _, ok := c.pwaSenders[k]; !ok && len(c.pwaSenders) >= deskMailSlots {
		delete(c.pwaSenders, oldest)
	}
	c.pwaSenders[k] = pwaOpenedSender{address: strings.Clone(address), expires: now.Add(15 * time.Minute)}
}

func (c *deskMailCache) pwaSenderAddress(k deskMailKey, now time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := c.pwaSenders[k]
	if !now.Before(item.expires) {
		delete(c.pwaSenders, k)
		return ""
	}
	return item.address
}

func (s *Server) pwaSenderInfo(ctx context.Context, q deskQuestion, boxes map[string]*store.MailConf) deskAnswer {
	if strings.HasPrefix(q.Screen, deskLetters) {
		return s.senderInfo(ctx, q, boxes)
	}
	code, ok := strings.CutPrefix(q.Screen, mailClientScreen+"letter~")
	if !ok {
		return deskAnswer{}
	}
	pos, err := parseClientPosition(code, true)
	cfg := boxes[pos.Account]
	if err != nil || cfg == nil || cfg.Auth != store.AuthEWS || cfg.Skipped(pos.Folder) {
		return deskAnswer{}
	}
	key := pwaLetterKey(deskMailboxKey(pos.Account, cfg), pos)
	address := s.deskData.mail.pwaSenderAddress(key, s.now())
	if address == "" {
		return deskAnswer{}
	}
	return s.lookupSender(ctx, q, pos.Account, address, cfg)
}
