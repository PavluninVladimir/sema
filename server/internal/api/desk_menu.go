package api

// Меню общее для всех документов приложении на Mac. Оно не зависит от вкладок
// текущего экрана. Право на разделы по-прежнему задаёт исходный список.
func deskMenu(screens []Screen) []Screen {
	out := make([]Screen, 0, len(screens)+1)
	for _, sc := range screens {
		switch sc.ID {
		case "inbox":
			sc.NoSelf, sc.Open, sc.Badge = false, true, ""
			if len(sc.Children) > 0 {
				compose := mailClientLink("new", "Написать")
				sc.Add = &compose
				sc.Children = append([]Screen(nil), sc.Children...)
				for j := range sc.Children {
					sc.Children[j].Badge = ""
				}
				for _, tab := range deskFolderTabs() {
					sc.Children = append(sc.Children, Screen{ID: tab.ID, Title: tab.Title})
				}
			}
		case "settings":
			sc.Words = deskSettingsWords(sc.Words)
		case "memory":
			continue // Все подразделы памяти открываются внутри Вики.
		case "tasks":
			out = append(out, Screen{ID: wikiScreen, Title: "Вики", Icon: "book-open", Tint: "blue", Words: "база знаний страницы проекты личные задачи сроки статусы память записи доступ"})
			sc.Title = "Задачи Сёмы"
		}
		out = append(out, sc)
	}
	return out
}

func deskFolderTabs() []Filter {
	return []Filter{{ID: mailClientScreen + "folders", Title: "Папки"}, {ID: mailClientScreen + "drafts", Title: "Черновики"}, {ID: mailClientScreen + "sent", Title: "Отправленные"}}
}
