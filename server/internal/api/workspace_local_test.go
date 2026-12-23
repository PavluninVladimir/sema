package api

import (
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWorkspaceLocalFirstRun(t *testing.T) {
	s, st := emptyServer(t)
	if mail, model := s.eng.Configured(); mail || model {
		t.Fatal("не пустой профиль")
	}
	addr, err := s.chatsActions(actionRequest{Action: "new_chat"})
	if err != nil {
		t.Fatal(err)
	}
	for _, phone := range []bool{false, true} {
		read := func(name string, snapshot bool, options ...screenOpt) *Document {
			t.Helper()
			d, e := s.buildScreenForPhone(name, "", "", defaultRows, phone, snapshot, options...)
			if e != nil {
				t.Fatalf("%s: %v", name, e)
			}
			return d
		}
		for _, entrance := range []string{"", "ask", "inbox", "tasks"} {
			if d := read(entrance, false); d.Active != "setup" {
				t.Errorf("%q: потеряно знакомство", entrance)
			}
		}
		for _, route := range []string{addr, allChatsScreen} {
			d := read(route, false)
			if d.Screen != route || d.Active == "setup" {
				t.Fatalf("телефон=%t, переход %s вернул %q (%q)", phone, route, d.Screen, d.Active)
			}
			if read(route, false, asGuest()).Active != "setup" || read(route, true).Active != "setup" || read(route, false, asPrefetch()).Active != "setup" {
				t.Fatal("чужой контекст получил исключение")
			}
		}
		if read("calendar:new", false).Active == "setup" || read("settings:models@new", false).Active == "setup" {
			t.Fatal("не открываются календарь или настройка модели")
		}
		title := "Личная беседа"
		if _, err := s.chatsActions(actionRequest{Action: "rename_chat", Target: addr[len("chat:"):], Params: map[string]string{"value": title}}); err != nil {
			t.Fatal(err)
		}
		d := read(addr, false)
		if d.Heading != title || d.Composer != nil || len(d.HeaderSelects) != 0 {
			t.Fatalf("неверное название или попытка отправки без модели, телефон=%v", phone)
		}
		content := d.Components
		if phone {
			if len(content) == 0 || content[0].Type != "crumb" || len(content[0].Actions) != 1 || content[0].Actions[0].Target != allChatsScreen || read(content[0].Actions[0].Target, false).Active == "setup" {
				t.Fatal("у беседы нет обратного пути к списку")
			}
			content = content[1:]
		}
		if len(content) != 1 || content[0].Style != "empty" || content[0].Subtitle != "Чат сохранён" || content[0].Caption == "" {
			t.Fatalf("пропало подтверждение создания, телефон=%v", phone)
		}
		ok := false
		for _, action := range d.ToolbarActions {
			if action.Action == "$goto" && action.Target == "settings:models@new" {
				ok = true
			}
		}
		if !ok {
			t.Fatal("не предложено подключить модель")
		}
	}
	id, err := (actionRequest{Target: addr[len("chat:"):]}).one()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetChatKind(id, store.ChatKindChannel); err != nil {
		t.Fatal(err)
	}
	d, err := s.buildScreen(addr, "", "", defaultRows)
	if err != nil || d.Active != "setup" {
		t.Fatal("исключение предоставлено каналу")
	}
}
