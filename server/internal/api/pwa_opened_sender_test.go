package api

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWAOpenedSenderBinding(t *testing.T) {
	var cache deskMailCache
	now := time.Now()
	source := deskSourceKey{name: "Почта", host: "localhost", auth: store.AuthEWS}
	pos := engine.MailPosition{Account: source.name, Folder: "INBOX", UID: 11, Validity: 1}
	key := pwaLetterKey(source, pos)
	const address = "author@example.test"
	cache.rememberPWASender(key, address, now)
	if cache.pwaSenderAddress(key, now) != address || len(cache.items) != 0 {
		t.Fatal("карточка должна обходиться без кэша писем Desk")
	}
	for i := 0; i < 5; i++ {
		other := key
		switch i {
		case 0:
			other.folder = "Archive"
		case 1:
			other.uid++
		case 2:
			other.validity++
		case 3:
			other.source.connection[0]++
		case 4:
			other.source.name = "Другой"
		}
		if cache.pwaSenderAddress(other, now) != "" {
			t.Fatal("неверная привязка отправителя", i)
		}
	}
	cache.forget(source.name, "Archive")
	if cache.pwaSenderAddress(key, now) != address {
		t.Fatal("очищена соседняя папка")
	}
	cache.forget(source.name, "INBOX")
	if cache.pwaSenderAddress(key, now) != "" {
		t.Fatal("очистка не удалила адрес")
	}
	for i := 0; i <= deskMailSlots; i++ {
		next := key
		next.uid += uint32(i)
		cache.rememberPWASender(next, address, now.Add(time.Duration(i)*time.Second))
	}
	if len(cache.pwaSenders) != deskMailSlots || cache.pwaSenderAddress(key, now) != "" {
		t.Fatal("лимит адресов")
	}
	cache.forget(source.name, "")
	if len(cache.pwaSenders) != 0 {
		t.Fatal("очистка ящика")
	}
	cache.rememberPWASender(key, address, now)
	if cache.pwaSenderAddress(key, now.Add(15*time.Minute)) != "" || len(cache.pwaSenders) != 0 {
		t.Fatal("срок действия адреса")
	}
}

func TestPWAOpenedSenderOnlyForLiveLetter(t *testing.T) {
	d := &Document{MailSender: &deskSender{Name: "Автор", Email: "a@example.test", Key: "abc", Exchange: true}, Screen: deskLetterAddress(0, 1, "")}
	if toScreen(d).Sender != nil {
		t.Fatal("карточка вне живой PWA")
	}
	d.pwaLive = true
	card := toScreen(d).Sender
	if card == nil || card.Key != "abc" || card.Name != "Автор" || card.Email != "a@example.test" || !card.Exchange {
		t.Fatal("потерян отправитель")
	}
	d.Screen = "inbox"
	if toScreen(d).Sender != nil {
		t.Fatal("карточка в списке")
	}
}
