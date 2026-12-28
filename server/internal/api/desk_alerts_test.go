package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskAlertsExcludeHiddenSources(t *testing.T) {
	s, st := testServer(t)
	put := func(key, source, level string) int64 {
		id, err := st.PutNotification(&store.Notification{Title: key, Source: source, Level: level, Due: "2020-01-01T10:00:00Z", Key: key})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	read := func() *Document {
		d, err := s.buildScreenForPhone("notifications", "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal([]any{d.Tabs, d.Components})
		for _, bad := range []string{"notifications@mail", "notifications@servers", "$push", "почтовый шум", "server:test"} {
			if strings.Contains(string(raw), bad) {
				t.Fatal(bad)
			}
		}
		if !strings.Contains(string(raw), "$desk_alerts") {
			t.Fatal("missing native action")
		}
		return d
	}
	for i := range 171 {
		put(fmt.Sprintf("почтовый шум%d", i), "mail", "ok")
	}
	put("ok", "core", "ok")
	put("server:test", "core", "alert")
	put("mail", "mail", "alert")
	if d := read(); d.Wait != "" || d.DeskAlert != 0 {
		t.Fatal("phantom badge", d.Wait, d.DeskAlert)
	}
	id := put("Запрос модуля", "module", "warn")
	if d := read(); d.Wait != "1" || d.DeskAlert != id {
		t.Fatal("missing real request", d.Wait, d.DeskAlert, id)
	}
	if n := st.CountWaitingNotifications(); n < 171 {
		t.Fatal("history changed")
	}
}

func TestPWAAndDeskNotificationOrderAndScope(t *testing.T) {
	s, st := testServer(t)
	add := func(source, title string) {
		t.Helper()
		if _, err := st.PutNotification(&store.Notification{
			Key: title, Source: source, Title: title, Level: "warn", State: store.NotifyOpen,
		}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(desk bool) (*Document, string) {
		t.Helper()
		d := &Document{desk: desk, deskLive: desk, pwaLive: !desk}
		if err := s.buildNotifications(d, "", 50); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(d.Components)
		if err != nil {
			t.Fatal(err)
		}
		return d, string(raw)
	}
	compare := func(populated bool) {
		t.Helper()
		a, desktop := read(true)
		b, pwa := read(false)
		if len(a.Tabs) != 2 || fmt.Sprint(a.Tabs) != fmt.Sprint(b.Tabs) || a.ActiveTab != b.ActiveTab || a.Subheading != b.Subheading {
			t.Fatalf("разный начальный вид: %v / %v", a.Tabs, b.Tabs)
		}
		if !strings.Contains(pwa, "push-offer") || strings.Contains(pwa, "$desk_alerts") || !strings.Contains(desktop, "$desk_alerts") || strings.Contains(desktop, "push-offer") {
			t.Fatal("перепутаны разрешения платформ")
		}
		for _, body := range []string{desktop, pwa} {
			first, second := strings.Index(body, "Первое событие"), strings.Index(body, "Второе событие")
			if (first >= 0) != populated || (second >= 0) != populated || populated && first <= second {
				t.Fatal("нарушен порядок запросов")
			}
		}
	}
	compare(false)
	add("core", "Первое событие")
	add("module", "Второе событие")
	compare(true)
	add("mail", "Событие почты")
	native, desk := read(true)
	web, pwa := read(false)
	if len(native.Tabs) != 2 || strings.Contains(desk, "Событие почты") || len(web.Tabs) != 5 || !strings.Contains(pwa, "Событие почты") {
		t.Fatalf("не сохранён состав источников: %v / %v", native.Tabs, web.Tabs)
	}
	st.CloseNotificationByKey("Событие почты", store.NotifyDone, "owner")
	add("core", "server:demo")
	st.CloseNotificationByKey("server:demo", store.NotifyDone, "owner")
	if web, _ := read(false); len(web.Tabs) != 5 || web.Tabs[1].ID != "notifications@servers" {
		t.Fatal("закрытый отчёт сервера должен оставаться доступен с вкладки «Серверы»")
	}
	d, err := s.buildScreenForPhone("notifications@servers", "", "", 50, false, false, func(o *screenOptions) { o.pwa = true })
	if err != nil || d.ActiveTab != "notifications@servers" || d.Screen != d.ActiveTab {
		t.Fatal("PWA не открыла выбранную вкладку серверов", err)
	}
}
