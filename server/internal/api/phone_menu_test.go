package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/web"
)

// Вкладки полосы берутся из самого меню: у пункта уже есть значок,
// название, счётчик и уровень, и второй список разошёлся бы с первым.
func TestBarTabsComeFromMenu(t *testing.T) {
	меню := []Screen{
		{ID: notifyScreen, Title: "Ждут вас · 4", Icon: "bell", Badge: "4", Level: LevelAlert},
		{ID: "inbox", Title: "Почта", Icon: "tray.full", Badge: "3"},
		{ID: "ask", Title: "Чаты", Icon: "bubble.left"},
	}
	got := barTabs(меню, []string{notifyScreen, "inbox", "модуля-нет"}, "inbox")
	if len(got) != 2 {
		t.Fatalf("раздела нет — вкладки быть не должно: %d вкладок", len(got))
	}
	if got[0].Title != "Уведомления" {
		t.Errorf("подпись вкладки должна стоять на месте, а не меняться со счётчиком: %q", got[0].Title)
	}
	if got[0].Icon != "bell" || got[1].Badge != "3" {
		t.Errorf("значок и счётчик должны приехать из меню: %+v", got)
	}
}

// Счётчик вкладки — тот же, что в меню: у свёрнутой «Почты» он собран с
// ящиков, и полоса не должна говорить другое число про то же самое.
func TestTabCounterCollectedFromChildren(t *testing.T) {
	почта := Screen{ID: "inbox", Title: "Почта", Icon: "tray.full", Children: []Screen{
		{ID: "inbox@a", Title: "a", Badge: "2"},
		{ID: "inbox@b", Title: "b", Badge: "1"},
	}}
	doc := &Document{Screen: "tasks", Screens: []Screen{почта}, PhoneTabs: []Screen{почта}}
	э := toScreen(doc)
	if len(э.TabBar) != 1 {
		t.Fatalf("вкладок %d", len(э.TabBar))
	}
	if э.TabBar[0].Count != "3" {
		t.Errorf("на полосе %q, а в меню собрано с ящиков 3", э.TabBar[0].Count)
	}
}

// Разметка телефона: полоса, ручка, шапка с хозяином, поиск и слова, по
// которым пункт находится.
func TestMarkupCarriesBarAndMenuSearch(t *testing.T) {
	doc := &Document{
		Screen: "tasks", Owner: "owner@example.org",
		Screens: []Screen{
			{ID: "tasks", Title: "Задачи", Icon: "clock", Words: "задачи расписание воркеры"},
			{ID: "inbox", Title: "Почта", Icon: "tray.full", Badge: "3"},
		},
		PhoneTabs: []Screen{{ID: "inbox", Title: "Почта", Icon: "tray.full", Badge: "3"}},
	}
	html, err := web.Render(toScreen(doc))
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, чего := range []string{`id="tabbar"`, `class="grabber"`, `class="menu-header"`, `id="menu-search"`,
		"owner@example.org", `data-words="задачи расписание воркеры"`} {
		if !strings.Contains(s, чего) {
			t.Errorf("в разметке нет %s", чего)
		}
	}
	// на полосе вкладка ведёт на экран тем же способом, что пункт меню
	if !strings.Contains(s, `<nav id="tabbar"`) || !strings.Contains(s, "tab-name") {
		t.Error("полоса вкладок не нарисована")
	}
}

// Хозяина нет — шапки нет: пустой кружок с пустой строкой хуже, чем её
// отсутствие.
func TestWithoutOwnerNoHeaderMenu(t *testing.T) {
	doc := &Document{Screen: "tasks", Screens: []Screen{{ID: "tasks", Title: "Задачи"}}}
	html, err := web.Render(toScreen(doc))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), `class="menu-header"`) {
		t.Error("шапка нарисована без хозяина")
	}
}

// У вложенного экрана нет отдельной кнопки. Выбор показывает раздел,
// который сервер уже указал для бокового меню.
func TestPhoneTabSelectedForDetail(t *testing.T) {
	for _, tc := range []struct{ screen, active string }{
		{"calendar:month", calendarScreen}, {"msg:42", "inbox"},
	} {
		doc := &Document{Screen: tc.screen, Active: tc.active, PhoneTabs: []Screen{{ID: "inbox"}, {ID: calendarScreen}, {ID: "ask"}}}
		for _, tab := range toScreen(doc).TabBar {
			if tab.Selected != (tab.Addr == tc.active) {
				t.Errorf("%s: вкладка %s, выбрана %v", tc.screen, tab.Addr, tab.Selected)
			}
		}
	}
}

func TestPhoneTabForArchivedMailbox(t *testing.T) {
	const archive = "inbox@archive@example.org"
	for _, screen := range []string{archive, "msg:42"} {
		doc := &Document{Screen: screen, Active: archive, PhoneTabs: []Screen{
			{ID: "tasks"}, {ID: "inbox", Children: []Screen{{ID: "inbox@other"}}},
		}}
		tabs := toScreen(doc).TabBar
		if len(tabs) != 2 || tabs[0].Selected || !tabs[1].Selected || tabs[1].Addr != "inbox" {
			t.Errorf("%s: вкладки архивного ящика %v", screen, tabs)
		}
		doc.PhoneTabs = doc.PhoneTabs[:1]
		if tabs := toScreen(doc).TabBar; len(tabs) != 1 || tabs[0].Selected {
			t.Errorf("%s: изменён выбор закреплённых вкладок %v", screen, tabs)
		}
	}
}

func TestPhoneTabForOpenMailFolder(t *testing.T) {
	const folder = mailClientScreen + "folder~archive"
	doc := &Document{Screen: folder, Active: folder, ActiveTab: folder, PanelKind: "mail",
		PhoneTabs: []Screen{{ID: "tasks"}, {ID: "inbox"}}}
	page := toScreen(doc)
	if len(page.TabBar) != 2 || page.TabBar[0].Selected || !page.TabBar[1].Selected || page.Tab != folder {
		t.Errorf("Папка %q, вкладки %v", page.Tab, page.TabBar)
	}
}

func TestPhoneTasksShortLabelKeepsDeskRoute(t *testing.T) {
	menu := []Screen{{ID: "tasks", Title: "Задачи Сёмы", Badge: "2"}}
	tabs := barTabs(menu, []string{"tasks"}, "inbox")
	if len(tabs) != 1 || tabs[0].ID != "tasks" || tabs[0].Title != "Задачи" ||
		tabs[0].Badge != "2" || menu[0].Title != "Задачи Сёмы" {
		t.Fatalf("подпись, адрес и счётчик задач: %v / %v", menu, tabs)
	}
}

func TestPhoneTabsPreserveOwnerChoice(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting("menu.tabs", "tasks,inbox"); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreen("calendar", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.PhoneTabs) != 2 || doc.PhoneTabs[0].ID != "tasks" || doc.PhoneTabs[1].ID != "inbox" {
		t.Errorf("сохранённый выбор изменился: %+v", doc.PhoneTabs)
	}
}

func TestPhonePWAUsesWikiTabAndKeepsPersonalTasks(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting("menu.tabs", "inbox,tasks,"+wikiScreen+","+personalScreen+",ask"); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreenForPhone(wikiScreen, "", "", 0, true, false, wikiPWALive)
	if err != nil {
		t.Fatal(err)
	}
	tabs := toScreen(doc).TabBar
	if len(tabs) != 3 || tabs[1].Addr != wikiScreen || tabs[1].Name != "Вики" ||
		tabs[1].Icon != "desk-book-open" || !web.HasIcon(tabs[1].Icon) || !tabs[1].Selected {
		t.Fatalf("нижняя панель: %+v", tabs)
	}
	if !slices.ContainsFunc(doc.Screens, func(item Screen) bool { return item.ID == personalScreen && item.Title == "Личные задачи" }) ||
		!slices.ContainsFunc(doc.Tabs, func(tab Filter) bool { return tab.ID == personalScreen }) {
		t.Fatalf("личные задачи должны открываться из меню и из Вики: %+v / %+v", doc.Screens, doc.Tabs)
	}
	desktop, err := s.buildScreenForPhone(wikiScreen, "", "", 0, false, false, wikiPWALive)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(desktop.PhoneTabs, func(item Screen) bool { return item.ID == "tasks" }) ||
		slices.ContainsFunc(desktop.Screens, func(item Screen) bool { return item.ID == personalScreen }) {
		t.Fatalf("навигация десктопа изменилась: %+v", desktop.PhoneTabs)
	}
}

func TestPhoneBellFollowsMenu(t *testing.T) {
	item := Screen{ID: notifyScreen, Title: "Уведомления", Badge: "4", Icon: "bell"}
	doc := &Document{Screen: "inbox", Screens: []Screen{item}}
	bell := toScreen(doc).PhoneBell
	if bell == nil || bell.Addr != notifyScreen || bell.Count != "4" {
		t.Fatalf("колокольчик не соответствует меню: %+v", bell)
	}
	for _, screen := range []string{notifyScreen, notifyScreen + "@requests"} {
		current := &Document{Screen: screen, Active: notifyScreen, Screens: []Screen{item}}
		if toScreen(current).PhoneBell != nil {
			t.Fatalf("колокольчик ведёт в текущий раздел %s", screen)
		}
	}
	doc.PhoneTabs = []Screen{item}
	if toScreen(doc).PhoneBell != nil {
		t.Fatal("дублирование закреплённых уведомлений")
	}
	if toScreen(&Document{}).PhoneBell != nil {
		t.Fatal("показан недоступный раздел")
	}
}
