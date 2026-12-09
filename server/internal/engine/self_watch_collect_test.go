package engine

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Сбор, который встал, — уведомление, ведущее на экран канала. WeChat
// 8 декабря 2026 перестал собирать молча: ошибку видел только тот, кто
// открыл экран WeChat. Уведомление уходит по каналам доставки (и на мак)
// и закрывается само, когда сбор пошёл.
func TestStuckCollectorNotifiesWithItsScreen(t *testing.T) {
	e, st := newTestEngine(t, "тест", nil)
	if err := st.SetSetting("watch.ceiling_min", "0"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, wechatPauseCap} {
		e.DroppedAt("settings:wechat", "WeChat", p, wechatPauseCap, "неверное имя аккаунта WeChat")
	}
	if n := e.checkPauses(); n == 0 {
		t.Fatal("сбор стоит, а находки нет")
	}
	open := openNotice(t, st, "watch:потолок:WeChat")
	if open == nil {
		t.Fatal("уведомления нет")
	}
	if !strings.Contains(open.Title, "WeChat") || !strings.Contains(open.Summary, "неверное имя аккаунта") {
		t.Errorf("не сказано, что и почему: %q / %q", open.Title, open.Summary)
	}
	if len(open.Actions) == 0 || open.Actions[0].Screen != "settings:wechat" {
		t.Errorf("уведомление ведёт не на экран WeChat: %+v", open.Actions)
	}
	e.LinkAlive("WeChat")
	if openNotice(t, st, "watch:потолок:WeChat") != nil {
		t.Error("сбор пошёл, а уведомление осталось открытым")
	}
}

// Ящик, который не открывается, идёт к тому же наблюдателю: раньше
// ошибка опроса жила только в журнале.
func TestMailboxThatDoesNotOpenIsWatched(t *testing.T) {
	e, st := newTestEngine(t, "тест", nil)
	if err := st.SetSetting("watch.ceiling_min", "0"); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close() // порт закрыт: соединение отвергается сразу
	e.conf.Mail = config.Mail{Name: "проба", Username: "проба", Password: "x", IMAPHost: "127.0.0.1", IMAPPort: port}
	if err := e.pollLocked(context.Background()); err == nil {
		t.Fatal("ящик на закрытом порту открылся")
	}
	if on, drops, _, _ := e.LinkState("Почта · проба"); on || drops != 1 {
		t.Fatalf("наблюдатель не знает про ящик: на связи %v, обрывов %d", on, drops)
	}
	e.checkPauses()
	open := openNotice(t, st, "watch:потолок:Почта · проба")
	if open == nil || len(open.Actions) == 0 || open.Actions[0].Screen != "settings:mail" {
		t.Fatalf("нет уведомления с переходом к почте: %+v", open)
	}
}

func openNotice(t *testing.T, st *store.Store, key string) *store.Notification {
	t.Helper()
	n, ok := st.OpenNotificationByKey(key)
	if !ok {
		return nil
	}
	return n
}
