package api

import (
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strings"
	"testing"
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
