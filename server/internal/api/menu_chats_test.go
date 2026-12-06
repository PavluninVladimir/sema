package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// В меню под «Чатами» — пять последних разговоров, разговор с Сёмой и
// открытый, остальное — «Все чаты · N» (ux-audit-fixes 6.1).
func TestMenuShowsRecentChatsAndAll(t *testing.T) {
	s, st := testServer(t)
	if err := st.EnsureAssistantChat(); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < 18; i++ {
		id, err := st.CreateChat(fmt.Sprintf("Разговор %02d", i))
		if err != nil {
			t.Fatal(err)
		}
		_ = st.AddChatMsgFromAt(id, "user", "", "привет", time.Now().Add(time.Duration(i)*time.Minute))
		ids = append(ids, id)
	}
	doc, err := s.buildScreen(fmt.Sprintf("chat:%d", ids[0]), "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	var chats []string
	var all string
	var walk func([]Screen)
	walk = func(list []Screen) {
		for _, э := range list {
			if strings.HasPrefix(э.ID, "chat:") {
				chats = append(chats, э.Title)
			}
			if э.ID == allChatsScreen {
				all = э.Title
			}
			walk(э.Children)
		}
	}
	for _, э := range doc.Screens {
		if э.ID == "ask" {
			walk(э.Children)
		}
	}
	// пять свежих (17…13), разговор с Сёмой и открытый «Разговор 00»
	if len(chats) != 7 {
		t.Errorf("в меню %d разговоров, ждали 7: %v", len(chats), chats)
	}
	joined := strings.Join(chats, "|")
	for _, want := range []string{"Разговор 17", "Разговор 13", "Разговор 00"} {
		if !strings.Contains(joined, want) {
			t.Errorf("в меню нет %q: %v", want, chats)
		}
	}
	if strings.Contains(joined, "Разговор 12") {
		t.Errorf("в меню лишний разговор: %v", chats)
	}
	if !strings.HasPrefix(all, "Все чаты · 19") {
		t.Errorf("нет пункта «Все чаты»: %q", all)
	}
	list, err := s.buildScreen(allChatsScreen, "", "", 50)
	if err != nil || list.Active != "ask" {
		t.Fatalf("экран «Все чаты»: %v %+v", err, list)
	}
	_ = store.ChatKindAssistant
}
