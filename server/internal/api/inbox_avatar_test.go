package api

import (
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// П01 и П12 — один и тот же отправитель на компьютере и телефоне.
func TestMailSenderAvatar(t *testing.T) {
	for _, tc := range []struct{ name, addr, want string }{
		{"Анна Ковалёва", "anna@example.ru", "АК"},
		{"  дмитрий   орлов ", "d@example.ru", "ДО"},
		{"ТСЖ «Северный»", "info@example.ru", "ТС"},
		{"Илья Смирнов", "", "ИС"},
		{"Аня", "", "А"},
		{"", "anna@example.ru", "A"},
		{"", "", "?"},
	} {
		m := &store.Message{FromName: tc.name, FromAddr: tc.addr}
		for screen, row := range map[string]Component{
			"входящие": msgRowIn(m, nil, ""),
			"поиск":    messageSearchQuery(m),
		} {
			if row.Avatar != tc.want {
				t.Errorf("%s, %q <%s>: инициалы %q, нужны %q", screen, tc.name, tc.addr, row.Avatar, tc.want)
			}
		}
	}
}

// У почтовых аватаров свои размеры в П01 и П12. Обычная строка остаётся без класса.
func TestMailSenderAvatarRendering(t *testing.T) {
	m := &store.Message{FromName: "Анна Ковалёва"}
	for _, row := range []Component{msgRowIn(m, nil, ""), messageSearchQuery(m)} {
		b := toBlock(row)
		if b.AvatarKind != "mail-sender" || b.Avatar != "АК" {
			t.Errorf("аватар в браузере %q, класс %q", b.Avatar, b.AvatarKind)
		}
	}
}
