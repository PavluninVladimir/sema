package api

import "github.com/PavluninVladimir/sema/server/internal/store"

// Не изменяем срез меню. Каналы, собеседники и ветки в исключение не входят.
func localSetupChats(chats []*store.Chat) []*store.Chat {
	var local []*store.Chat
	for _, c := range chats {
		if c.Parent == 0 && (c.Kind == "" || c.Kind == store.ChatKindAssistant) {
			local = append(local, c)
		}
	}
	return local
}
