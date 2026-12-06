package api

import (
	"strconv"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func myChatsMenu(doc *Document) []Screen {
	for _, group := range doc.Screens[0].Children {
		if group.Title == "Мои чаты" {
			return group.Children
		}
	}
	return nil
}

// Чаты во главе угла: Сёма открывается разговором, а не разбором почты,
// пункт «Чаты» стоит первым и несёт счётчик ждущих, а отдельного пункта
// «Ждут вас» в меню нет — всё, что ждёт решения, приходит карточкой в
// разговор с Сёмой, туда же, где человек отвечает.
func TestChatsComeFirst(t *testing.T) {
	s, st := testServer(t)
	conversation, _ := st.CreateChat("Telegram · Вадим")
	сёма, _ := st.CreateThread(conversation, store.ChatKindSema, 0, "Сёма · Вадим")
	_ = st.AddChatMsg(сёма, "assistant", "утренняя сводка готова")

	doc, err := s.buildScreen("", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}

	// пустой адрес открывает разговор с Сёмой — и в меню видно, какой
	// именно: адрес «ask» сам по себе не говорит, где человек стоит
	if doc.Heading != "Сёма" || doc.Active == "chat:"+strconv.FormatInt(сёма, 10) {
		t.Errorf("открыт не разговор с Сёмой, а %q", doc.Active)
	}

	// «Чаты» — первый пункт меню, а «Уведомления» — сразу за ними: владелец
	// вернул пункт в меню 17 сентября 2026
	if len(doc.Screens) < 2 || doc.Screens[0].ID != "ask" {
		t.Fatalf("первый пункт меню не «Чаты»: %+v", doc.Screens)
	}
	if doc.Screens[1].ID != notifyScreen {
		t.Errorf("сразу за «Чатами» не «Уведомления», а %q", doc.Screens[1].Title)
	}

	myChats := myChatsMenu(doc)
	if len(myChats) != 1 || myChats[0].ID != doc.Active {
		t.Fatalf("основной разговор должен быть в «Моих чатах»: %+v", myChats)
	}
	for _, group := range doc.Screens[0].Children {
		if group.ID == "ask" || strings.HasPrefix(group.ID, "chat:") {
			t.Errorf("под «Чатами» остался отдельный разговор %q", group.Title)
		}
	}
	// и безымянной строки «Обзор» у узла нет
	if !doc.Screens[0].NoSelf {
		t.Error("у «Чатов» рисуется строка «Обзор» — она двойник разговора с Сёмой")
	}
	п := toMenuItem(doc.Screens[0], "ask", "")
	if п.Addr != "" {
		t.Errorf("у узла «Чаты» есть свой адрес %q — клиент нарисует «Обзор»", п.Addr)
	}
	if !toMenuItem(myChats[0], doc.Active, "").Selected {
		t.Error("основной разговор не выделен в меню")
	}
}

// Где ждёт запись — видно точкой уровня на самом разговоре, а сколько
// их — сказано словами в подписи разговора. Числа в меню быть не может:
// цифра рядом с названием чата читается как непрочитанные сообщения.
func TestWhereRecordWaitsShownByDot(t *testing.T) {
	s, st := testServer(t)
	conversation, _ := st.CreateChat("Telegram · Вадим")
	сёма, _ := st.CreateThread(conversation, store.ChatKindSema, 0, "Сёма · Вадим")
	_ = st.AddChatMsg(сёма, "assistant", "смотрю")
	if _, err := st.PutNotification(&store.Notification{
		Key: "servers:daily", Source: "module:watch", Level: "warn",
		Title: "Требует внимания", State: store.NotifyOpen,
		Actions: []store.NotifyAction{{Kind: "module", Fn: "ok", Label: "Решить"}},
	}); err != nil {
		t.Fatal(err)
	}

	doc, err := s.buildScreen("", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, д := range myChatsMenu(doc) {
		if д.ID != doc.Active {
			continue
		}
		// числа тут быть не должно: цифра рядом с названием чата
		// читается как «столько непрочитанных сообщений»
		if д.Badge != "" {
			t.Errorf("на разговоре стоит число %q — его читают как непрочитанные сообщения", д.Badge)
		}
		if д.Level == "" {
			t.Error("на разговоре с Сёмой нет точки уровня — не видно, где ждёт запись")
		}
		if !strings.Contains(doc.Subheading, "ждёт вас") {
			t.Errorf("в подписи разговора не сказано, сколько ждёт: %q", doc.Subheading)
		}
		return
	}
	t.Fatal("разговора с Сёмой нет в меню")
}

// Счётчик рядом со словом «Чаты» — это непрочитанные разговоры, а не
// число ждущих записей: в списке переписки цифру читают именно так.
func TestChatCounterIsAboutUnread(t *testing.T) {
	s, st := testServer(t)
	conversation, _ := st.CreateChat("Telegram · Вадим")
	сёма, _ := st.CreateThread(conversation, store.ChatKindSema, 0, "Сёма · Вадим")
	_ = st.AddChatMsg(сёма, "assistant", "смотрю")
	s.markChatRead(conversation)
	s.markChatRead(сёма)

	// три записи ждут решения, но непрочитанных разговоров нет
	for _, k := range []string{"a", "b", "c"} {
		if _, err := st.PutNotification(&store.Notification{
			Key: k, Source: "core", Level: "warn", Title: "ждёт " + k, State: store.NotifyOpen,
		}); err != nil {
			t.Fatal(err)
		}
	}

	doc, err := s.buildScreen("", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	чаты := doc.Screens[0]
	if чаты.Badge != "" {
		t.Errorf("счётчик «Чатов» показывает %q, хотя непрочитанных разговоров нет", чаты.Badge)
	}
	if чаты.Level == "" {
		t.Error("ждущие записи есть, а точки уровня на «Чатах» нет")
	}
}

// Запись, которая ждёт решения, приходит в разговор с Сёмой одной строкой
// «1 решение ждёт вас» (ux-audit-fixes 7.10), а не карточкой; в обычном
// чате её нет — там говорят с человеком, а не с Сёмой.
func TestWaitingArriveInSemaConversation(t *testing.T) {
	s, st := testServer(t)
	conversation, _ := st.CreateChat("Telegram · Мила")
	сёма, _ := st.CreateThread(conversation, store.ChatKindSema, 0, "Сёма · Мила")
	_ = st.AddChatMsg(сёма, "assistant", "смотрю")
	_ = st.AddChatMsg(conversation, "peer", "привет")

	_, err := st.PutNotification(&store.Notification{
		Key: "servers:daily", Source: "module:watch", Level: "warn",
		Title: "Требует внимания: srv-vpn", State: store.NotifyOpen,
		Actions: []store.NotifyAction{{Kind: "module", Fn: "ok", Label: "Решить"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	has := func(chatID int64, text string) bool {
		doc, err := s.buildScreen("chat:"+strconv.FormatInt(chatID, 10), "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var walk func([]Component) bool
		walk = func(cs []Component) bool {
			for _, c := range cs {
				if strings.Contains(c.Title, text) || strings.Contains(c.Subtitle, text) {
					return true
				}
				if walk(c.Children) {
					return true
				}
			}
			return false
		}
		return walk(doc.Components)
	}

	doc, err := s.buildScreen("ask", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	main, err := strconv.ParseInt(strings.TrimPrefix(doc.Active, "chat:"), 10, 64)
	if err != nil || main == сёма || !has(main, "1 решение ждёт вас") {
		t.Error("запись не пришла в разговор с Сёмой")
	}
	if has(main, "Требует внимания") {
		t.Error("в разговоре с Сёмой карточка записи вместо одной строки")
	}
	if has(conversation, "ждёт вас") {
		t.Error("запись попала в чат с человеком — там говорят не с Сёмой")
	}
}

// Спокойные записи (ok) в ленту не попадают вовсе: решать в них нечего,
// а строка «ждут вас» считает только решения и дела (ux-audit-fixes 7.10).
func TestCalmRecordsStayOutOfFeed(t *testing.T) {
	s, st := testServer(t)
	conversation, _ := st.CreateChat("Telegram · Вадим")
	сёма, _ := st.CreateThread(conversation, store.ChatKindSema, 0, "Сёма · Вадим")
	_ = st.AddChatMsg(сёма, "assistant", "готово")

	for _, host := range []string{"Microtik", "srv-vpn", "WireGuard", "srv-bots"} {
		if _, err := st.PutNotification(&store.Notification{
			Key: "night:" + host, Source: "core", Level: "ok",
			Title: host + " · ночная смена", State: store.NotifyOpen,
		}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := s.buildScreen("ask", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range doc.Components {
		if strings.Contains(c.Title+c.Subtitle, "ночная смена") || c.ID == "waiting-line" {
			t.Errorf("спокойная запись в ленте: %+v", c)
		}
	}
}

// На свежей установке чатов ещё нет: «Чаты» — обычная кнопка, и она
// обязана вести на экран разговора. Признак «без своей строки» гасит
// адрес только у узла с детьми, иначе кнопка без детей стала бы мёртвой.
func TestChatsOpenWithoutASingleConversation(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen("files", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	чаты := doc.Screens[0]
	if len(чаты.Children) != 0 {
		t.Fatalf("на пустой установке у «Чатов» есть дети: %+v", чаты.Children)
	}
	п := toMenuItem(чаты, "files", "")
	if п.IsNode {
		t.Fatal("без разговоров «Чаты» не должны быть раскрывающимся узлом")
	}
	if п.Addr != "ask" {
		t.Errorf("кнопка «Чаты» без разговоров никуда не ведёт: адрес %q", п.Addr)
	}
}

// Записи видны в самостоятельном разговоре, включая установку со старыми ветками.
func TestRecordsOnlyInMainConversation(t *testing.T) {
	s, st := testServer(t)
	я, _ := st.CreateChat("Telegram · Вадим")
	первая, _ := st.CreateThread(я, store.ChatKindSema, 0, "Сёма · Вадим")
	мила, _ := st.CreateChat("Telegram · Мила")
	вторая, _ := st.CreateThread(мила, store.ChatKindSema, 0, "Сёма · Мила")
	_ = st.AddChatMsg(первая, "assistant", "готово")
	_ = st.AddChatMsg(вторая, "assistant", "смотрю")
	if _, err := st.PutNotification(&store.Notification{
		Key: "servers:daily", Source: "module:watch", Level: "warn",
		Title: "Требует внимания: srv-vpn", State: store.NotifyOpen,
		Actions: []store.NotifyAction{{Kind: "module", Fn: "ok", Label: "Решить"}},
	}); err != nil {
		t.Fatal(err)
	}

	has := func(chatID int64) bool {
		doc, err := s.buildScreen("chat:"+strconv.FormatInt(chatID, 10), "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range doc.Components {
			if strings.Contains(c.Title+c.Subtitle, "ждёт вас") {
				return true
			}
		}
		return false
	}
	doc, err := s.buildScreen("", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	главный, err := strconv.ParseInt(strings.TrimPrefix(doc.Active, "chat:"), 10, 64)
	if err != nil || главный == первая || главный == вторая || !has(главный) {
		t.Error("запись не пришла в главный разговор с Сёмой")
	}
	if has(первая) || has(вторая) {
		t.Error("запись попала в ветку мессенджера")
	}
	if err := st.RenameChat(главный, "Telegram · Мой разговор"); err != nil {
		t.Fatal(err)
	}
	phone, err := s.buildScreenForPhone("ask", "Мои чаты", "", 0, true, false)
	if err != nil {
		t.Fatal(err)
	}
	myChats := myChatsMenu(phone)
	if phone.Heading != "Чаты" || len(myChats) != 1 || myChats[0].ID != doc.Active || myChats[0].Title != "Telegram · Мой разговор" {
		t.Fatalf("переименованный разговор на телефоне должен остаться в «Моих чатах»: %+v", myChats)
	}
	if row := docByID(phone, "чат-"+strconv.FormatInt(главный, 10)); row == nil || row.Subtitle != myChats[0].Title {
		t.Errorf("нет строки основного разговора в отфильтрованном списке: %+v", row)
	}
}

// Меню по макету 16 сентября 2026: у разделов цветные значки, у групп
// мессенджеров — плитки, у разговора с Сёмой — инициалы, блоки разделены
// чертой. Цвет значка — оттенок раздела, а не состояние.
func TestMenuMatchesMockup(t *testing.T) {
	s, st := testServer(t)
	я, _ := st.CreateChat("Telegram · Вадим")
	главный, _ := st.CreateThread(я, store.ChatKindSema, 0, "Сёма · Вадим")
	_ = st.AddChatMsg(главный, "assistant", "готово")
	семья, _ := st.CreateChat("MAX · Семья")
	_ = st.AddChatMsg(семья, "peer", "ужин")

	doc, err := s.buildScreen("", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	по := map[string]Screen{}
	for _, э := range doc.Screens {
		по[э.ID] = э
	}
	for id, оттенок := range map[string]string{
		"ask": "blue", "inbox": "blue", "tasks": "blue", "scripts": "violet",
		"modules": "green", "memory": "orange", "health": "red",
	} {
		if по[id].Tint != оттенок {
			t.Errorf("у раздела %s оттенок %q, а по макету %q", id, по[id].Tint, оттенок)
		}
	}
	if по["modules"].Icon != "cube" {
		t.Errorf("у «Модулей» значок %q, а по макету куб", по["modules"].Icon)
	}
	for _, id := range []string{notifyScreen, "files", "settings"} {
		if !по[id].Divider {
			t.Errorf("над «%s» нет черты между блоками", по[id].Title)
		}
	}
	// «Уведомления» и «Почта» — один блок входящего: черты между ними нет
	if по["inbox"].Divider {
		t.Error("между «Уведомлениями» и «Почтой» черта — это один блок")
	}
	if по["ask"].GroupIcon == "" {
		t.Error("у подписи «Переписка» нет значка")
	}

	var сёма, telegram, max *Screen
	for i, ребёнок := range по["ask"].Children {
		switch ребёнок.Title {
		case "Telegram":
			telegram = &по["ask"].Children[i]
		case "MAX":
			max = &по["ask"].Children[i]
		}
	}
	myChats := myChatsMenu(doc)
	for i, chat := range myChats {
		if chat.Title == "Сёма" {
			сёма = &myChats[i]
		}
	}
	if сёма == nil || сёма.Initials != "С" {
		t.Errorf("у разговора с Сёмой нет инициала «С»: %+v", сёма)
	}
	if telegram == nil || !telegram.Tile || telegram.Icon != "logo.telegram" {
		t.Errorf("группа Telegram не плиткой с логотипом: %+v", telegram)
	}
	if max == nil || !max.Tile || max.Icon != "logo.max" {
		t.Errorf("группа MAX не плиткой с логотипом: %+v", max)
	}

	// один ящик — у «Почты» нет строки-двойника «Обзор»
	if len(по["inbox"].Children) == 1 && !по["inbox"].NoSelf {
		t.Error("у «Почты» с одним ящиком рисуется «Обзор» — двойник единственного ящика")
	}
}

// Инициалы — две первые буквы слов, разделители словом не считаются.
func TestInitials(t *testing.T) {
	for вход, want := range map[string]string{
		"Сёма · Вадим": "СВ", "Про отпуск": "ПО", "Мила": "М", "": "",
	} {
		if got := initials(вход); got != want {
			t.Errorf("инициалы(%q) = %q, ждали %q", вход, got, want)
		}
	}
}

// Пункт «Уведомления» в меню постоянный: не пропадает, когда ждать нечему,
// и не меняет название. «Ждут вас» и «Уведомления» сменяли друг друга, а
// меню от перехода меняться не должно.
func TestNotificationsItemIsPermanent(t *testing.T) {
	s, st := testServer(t)
	найти := func() *Screen {
		doc, err := s.buildScreen("", "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for i := range doc.Screens {
			if doc.Screens[i].ID == notifyScreen {
				return &doc.Screens[i]
			}
		}
		return nil
	}

	// ждать нечему — пункт на месте, без счётчика
	empty := найти()
	if empty == nil {
		t.Fatal("пункта «Уведомления» нет в меню, когда ждать нечему")
	}
	if empty.Badge != "" {
		t.Errorf("ждать нечему, а у пункта счётчик %q", empty.Badge)
	}

	// запись ждёт решения — тот же пункт, то же название, со счётчиком
	if _, err := st.PutNotification(&store.Notification{
		Key: "servers:daily", Source: "module:watch", Level: "warn",
		Title: "Требует внимания", State: store.NotifyOpen,
		Actions: []store.NotifyAction{{Kind: "module", Fn: "ok", Label: "Решить"}},
	}); err != nil {
		t.Fatal(err)
	}
	ждёт := найти()
	if ждёт == nil || ждёт.Title != empty.Title {
		t.Errorf("название пункта сменилось: было %q, стало %+v", empty.Title, ждёт)
	}
	if ждёт != nil && ждёт.Badge == "" {
		t.Error("запись ждёт решения, а счётчика у пункта нет")
	}
}
