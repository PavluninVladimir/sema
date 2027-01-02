package web

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestDeskShellUsesActiveContextAndOneNotificationLink(t *testing.T) {
	scr := Screen{Owner: "Ольга", Addr: "inbox@work", Tab: "mail-client:received", PanelKind: "mail", Items: []Item{
		{Key: "ask", Addr: "ask", Name: "Чаты"},
		{Key: "notifications", Addr: "notifications", Name: "Уведомления", Count: "171"},
		{Key: "inbox", Go: "inbox", Name: "Почта", Children: []Item{{
			Key: "inbox", Addr: "inbox", Children: []Item{{Key: "inbox@work", Addr: "inbox@work", Name: "Работа", Selected: true}},
		}}},
		{Key: "calendar", Addr: "calendar", Name: "Календарь"},
		{Key: "tasks:personal", Addr: "tasks:personal", Name: "Задачи"},
		{Key: "settings", Addr: "settings", Name: "Настройки"},
	}}
	doc := renderDeskShellTestScreen(t, scr)
	var roots, selected []string
	spaces := 0
	visitDeskShellTestNodes(doc, func(node *html.Node) {
		if deskShellTestAttr(node, "aria-label") == "Пространства и профили" {
			spaces++
			if deskShellTestAttr(node, "aria-controls") != "desk-settings" || deskShellTestAttr(node, "data-centre-owner") != scr.Owner {
				t.Error("кнопка пространства потеряла владельца или ссылку на панель")
			}
		}
		if name := deskShellTestAttr(node, "data-desk-root"); name != "" {
			roots = append(roots, name)
			if deskShellTestAttr(node, "aria-current") == "page" {
				selected = append(selected, name)
			}
			if name == "notifications" && deskShellTestAttr(node, "aria-label") != "Уведомления · 171" {
				t.Error("потерян счётчик колокольчика")
			}
		}
	})
	if spaces != 1 {
		t.Fatalf("ожидалась одна кнопка пространства, получено %d", spaces)
	}
	if !reflect.DeepEqual(roots, []string{"inbox", "calendar", "tasks:personal", "ask", "settings", "notifications"}) {
		t.Fatalf("порядок основной полосы: %v", roots)
	}
	if !reflect.DeepEqual(selected, []string{"inbox"}) {
		t.Fatalf("активные пункты основной полосы: %v", selected)
	}
	nav := deskShellNavigation(scr)
	if len(nav.Context) != 1 || nav.Context[0].Addr != "inbox@work" {
		t.Fatalf("контекст активного раздела: %#v", nav.Context)
	}
	scr.PanelKind = "sections"
	scr.Panel = []Item{{Addr: "settings", Name: "Обзор", Selected: true}}
	scr.Addr = "settings"
	if got := deskShellNavigation(scr); !got.Toggle || len(got.Context) != 0 {
		t.Fatalf("выданной панели должен принадлежать контекст: %#v", got)
	}
}

func TestMailFolderKeepsPanelAddressAndSelectsFoldersTab(t *testing.T) {
	const folder = "mail-client:folder~archive"
	doc := renderDeskShellTestScreen(t, Screen{
		Addr: folder, Tab: folder, PanelKind: "mail", PanelTitle: "Архив",
		Tabs: []Chip{{Addr: "inbox", Name: "Письма"}, {Addr: "mail-client:folders", Name: "Папки"}},
	})
	var panel string
	var selected []string
	visitDeskShellTestNodes(doc, func(n *html.Node) {
		if deskShellTestAttr(n, "id") == "panel" {
			panel = deskShellTestAttr(n, "data-mail-folder")
		}
		if deskShellTestAttr(n, "role") == "tab" && deskShellTestAttr(n, "aria-selected") == "true" {
			selected = append(selected, deskShellTestAttr(n, "href"))
		}
	})
	if panel != folder || !reflect.DeepEqual(selected, []string{"#screen=mail-client%3afolders"}) {
		t.Errorf("Панель %q, выбранные вкладки %v", panel, selected)
	}
}

func TestWikiToolbarKeepsPrimaryActionOutsideMobileMenu(t *testing.T) {
	const addr = "tasks:personal~wiki"
	doc := renderDeskShellTestScreen(t, Screen{
		Addr: addr, Tab: addr, Tabs: []Chip{{Addr: addr, Name: "Страницы"}},
		Buttons: []Button{
			{Kind: "primary", Name: "Новая страница", Action: "$goto", Target: addr + ":new"},
			{Name: "Шаблоны", Action: "$goto", Target: "tasks:personal~templates"},
			{Name: "Импорт через MCP", Action: "$goto", Target: "tasks:personal~import"},
		},
		MenuButtons: []Button{
			{Name: "Другие страницы", Action: "$goto", Target: addr + ":other"},
		},
	})
	var actions, mobileActions []string
	var menus int
	visitDeskShellTestNodes(doc, func(n *html.Node) {
		if n.Data != "details" || n.Parent == nil || deskShellTestAttr(n.Parent, "class") != "controls" {
			return
		}
		menus++
		if strings.Contains(deskShellTestAttr(n, "class"), "wiki-mobile-action") {
			t.Error("общее меню должно оставаться доступным на широком экране")
		}
		visitDeskShellTestNodes(n, func(child *html.Node) {
			if child.Data == "button" {
				action := deskShellTestAttr(child, "hx-get")
				actions = append(actions, action)
				if strings.Contains(deskShellTestAttr(child, "class"), "wiki-mobile-action") {
					mobileActions = append(mobileActions, action)
				}
			}
		})
	})
	wantMobile := []string{"/ui?screen=tasks%3Apersonal~templates", "/ui?screen=tasks%3Apersonal~import"}
	want := append(wantMobile, "/ui?screen=tasks%3Apersonal~wiki%3Aother")
	if menus != 1 || !reflect.DeepEqual(actions, want) || !reflect.DeepEqual(mobileActions, wantMobile) {
		t.Fatalf("меню Вики: %d, действия: %v, только на телефоне: %v", menus, actions, mobileActions)
	}
}

func TestDeskShellSharesTheContentContractAcrossSections(t *testing.T) {
	if got := deskContentKind(Screen{FirstRun: true}); got != "setup" {
		t.Errorf("первый запуск без адреса распознан как %s", got)
	}
	for _, tt := range []struct {
		address, kind, extension string
	}{
		{"inbox@work", "mail", "data-content-sidecar"},
		{"msg:44", "mail", "data-content-sidecar"},
		{"calendar:day", "calendar", "data-calendar-parity"},
		{"agenda", "agenda", "data-agenda-parity"},
		{"tasks:personal~working", "tasks", "data-personal-parity"},
		{"tasks:personal~wiki@home", "wiki", "data-content-sidecar"},
		{"memory:log", "memory", ""},
		{"settings:models", "models", ""},
		{"settings:agents", "agents", ""},
		{"settings:files", "settings", ""},
		{"files", "files", ""},
		{"health", "health", ""},
		{"chat:15", "chat", ""},
		{"notifications", "notifications", ""},
		{"scripts:one", "scripts", ""},
		{"modules", "modules", ""},
		{"setup", "setup", ""},
		{"unknown", "general", ""},
	} {
		t.Run(tt.address, func(t *testing.T) {
			doc := renderDeskShellTestScreen(t, Screen{Addr: tt.address, Title: "Раздел"})
			var screen, feed *html.Node
			hasExtension, hasPrivateAction := false, false
			visitDeskShellTestNodes(doc, func(node *html.Node) {
				switch deskShellTestAttr(node, "id") {
				case "screen":
					screen = node
				case "feed":
					feed = node
				}
				for _, attr := range node.Attr {
					hasExtension = hasExtension || tt.extension != "" && attr.Key == tt.extension
					hasPrivateAction = hasPrivateAction || attr.Key == "data-centre-open" || attr.Key == "data-desk-root" || attr.Key == "data-desk-space"
				}
			})
			if screen == nil || feed == nil || deskShellTestAttr(screen, "data-content-parity") != tt.kind ||
				deskShellTestAttr(screen, "data-screen") != tt.address {
				t.Fatalf("потерян договор оболочки для %s", tt.address)
			}
			if hasPrivateAction || tt.extension != "" && !hasExtension {
				t.Fatalf("неожиданный набор действий или отсутствует точка расширения: %s", tt.address)
			}
			if feed.Parent != screen {
				t.Fatal("у экрана без вкладок лента оказалась внутри шапки")
			}
		})
	}
}

func TestDeskShellOpensAgendaThroughSpace(t *testing.T) {
	for _, addr := range []string{"calendar:seven", "health", "settings:agents", "tasks:personal", "agenda"} {
		t.Run(addr, func(t *testing.T) {
			doc := renderDeskShellTestScreen(t, Screen{Addr: addr, Owner: "Ольга", Items: []Item{
				{Key: "settings", Addr: "settings", Name: "Настройки"},
				{Key: "agenda", Addr: "agenda", Name: "Все пространства"},
			}})
			separateRail, desktopSpace, mobileEntry := false, false, false
			visitDeskShellTestNodes(doc, func(node *html.Node) {
				separateRail = separateRail || deskShellTestAttr(node, "data-desk-root") == "agenda"
				agenda := false
				for _, attr := range node.Attr {
					agenda = agenda || attr.Key == "data-centre-has-agenda"
				}
				if agenda {
					desktopSpace = desktopSpace || strings.Contains(deskShellTestAttr(node, "class"), "desk-space")
					mobileEntry = mobileEntry || strings.Contains(deskShellTestAttr(node, "class"), "space-picker")
				}
			})
			if separateRail || !desktopSpace || !mobileEntry {
				t.Fatalf("повестка должна открываться из меню пространства: rail=%t desktop=%t mobile=%t", separateRail, desktopSpace, mobileEntry)
			}
		})
	}
}

func TestDeskShellVersionedAssetsAndCentreScope(t *testing.T) {
	handler := Handler()
	for _, path := range []string{
		"/", "/desk_shell.css", "/desk_shell.js", "/sw.js",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s: статус %d", path, response.Code)
		}
		body := response.Body.String()
		switch path {
		case "/", "/sw.js":
			for _, name := range []string{"/shell.css", "/desk_shell.js", "/calendar_parity.js", "/agenda_parity.js", "/content_parity.js"} {
				if !strings.Contains(body, name+"?v="+Build()) || !IsShell(name) {
					t.Errorf("%s: %s не подключён к версии оболочки", path, name)
				}
			}
			if path == "/" && (strings.Contains(body, `<script src="/calendar_parity.js`) || strings.Contains(body, `<script src="/agenda_parity.js`)) {
				t.Error("календари загружаются на любом первом экране")
			}
			if path == "/" && !strings.Contains(body, `id="desk-settings"`) {
				t.Error("нет отдельной области настроек")
			}
		case "/desk_shell.css":
			if !strings.HasPrefix(response.Header().Get("Content-Type"), "text/css") {
				t.Error("стили оболочки не отданы как CSS")
			}
			for _, token := range []string{"#FBFAF7", "#1B1D22", "#0B0E15", "52px", "236px", "248px", "520px"} {
				if !strings.Contains(body, token) {
					t.Errorf("отсутствует параметр оболочки %s", token)
				}
			}
		case "/desk_shell.js":
			if !strings.Contains(response.Header().Get("Content-Type"), "javascript") {
				t.Error("скрипт оболочки не отдан как JavaScript")
			}
		}
	}
}

func TestSharedInterfaceIconsAreVersionedAndAvailableOffline(t *testing.T) {
	path := "/" + iconSpriteName + "?v=" + Build()
	if !IsShell("/" + iconSpriteName) {
		t.Fatal("общие значки недоступны на этапе загрузки оболочки")
	}
	response := httptest.NewRecorder()
	Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(response.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("значки: HTTP %d, заголовки %v", response.Code, response.Header())
	}
	sprite := response.Body.String()
	for _, tt := range []struct{ name, class, symbol string }{
		{"calendar", "tab-icon", "calendar-tab"},
		{"calendar", "desk-rail-icon", "calendar"},
		{"gearshape", "icon-18", "gearshape"},
	} {
		if !strings.Contains(sprite, `id="`+tt.symbol+`"`) ||
			!strings.Contains(string(Icon(tt.name, tt.class)), `href="`+path+"#"+tt.symbol+`"`) {
			t.Errorf("значок %s не найден в общей графике", tt.symbol)
		}
	}
	response = httptest.NewRecorder()
	Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/sw.js", nil))
	if !strings.Contains(response.Body.String(), path) {
		t.Error("общая графика отсутствует среди ресурсов для работы без сети")
	}
}

func TestSettingsChoiceLabelsKeepSubmittedValuesAndRevision(t *testing.T) {
	const heading = "Статус"
	for _, kind := range []string{"segments", "chips", "checks", "picker"} {
		t.Run(kind, func(t *testing.T) {
			doc := renderDeskShellTestScreen(t, Screen{Addr: "settings:sample", Blocks: []Block{{
				Kind: "форма", Style: "rows", ID: "choices", Deferred: true,
				Fields: []Field{{
					Kind: kind, Name: "status", Label: heading, Value: "working",
					Options: []string{"todo", "working", "done"}, OptionLabels: []string{"К выполнению", "В работе"},
					Revision: "42",
				}},
			}}})
			options := map[string]string{}
			revision := ""
			visitDeskShellTestNodes(doc, func(node *html.Node) {
				if value := deskShellTestAttr(node, "data-revision"); value != "" {
					revision = value
				}
				if node.Data == "option" {
					options[deskShellTestAttr(node, "value")] = strings.TrimSpace(node.FirstChild.Data)
					return
				}
				if node.Data != "label" {
					return
				}
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					if child.Data != "input" || child.NextSibling == nil {
						continue
					}
					value := deskShellTestAttr(child, "value")
					if kind == "checks" && value == "true" {
						value = strings.TrimPrefix(deskShellTestAttr(child, "name"), "status.")
					} else if deskShellTestAttr(child, "name") != "status" {
						continue
					}
					options[value] = strings.TrimSpace(child.NextSibling.Data)
				}
			})
			want := map[string]string{"todo": "К выполнению", "working": "В работе", "done": "done"}
			if !reflect.DeepEqual(options, want) || revision != "42" {
				t.Fatalf("подписи, значения или ревизия потерялись: %v, ревизия %q", options, revision)
			}
		})
	}
}

func renderDeskShellTestScreen(t *testing.T, scr Screen) *html.Node {
	t.Helper()
	markup, err := Render(scr)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(string(markup)))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func visitDeskShellTestNodes(node *html.Node, visit func(*html.Node)) {
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		visitDeskShellTestNodes(child, visit)
	}
}

func deskShellTestAttr(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

func TestRailSharesDeskSymbolsAndCalendarToggle(t *testing.T) {
	for family, want := range map[string]string{
		"inbox": "mail", "calendar": "calendar", "tasks:personal": "list-checks", "tasks:personal~wiki": "book-open",
		"tasks": "clock", "ask": "messages-square", "files": "files", "scripts": "code-xml",
		"modules": "puzzle", "health": "activity", "settings": "settings", "notifications": "bell",
		"inbox@work": "inbox", "mail-client:folder~work": "folder", "mail-client:drafts": "file", "mail-client:sent": "send", "unknown": "blocks",
	} {
		item := deskNavItem{Family: family}
		if got := deskRailIcon(item); got != "desk-"+want || !HasIcon(got) {
			t.Errorf("%s получил значок %q", family, got)
		}
	}
	for id := range deskIconPaths {
		if !strings.Contains(string(iconSprite), `<symbol id="`+id+`" viewBox="0 0 24 24"`) ||
			!strings.Contains(string(Icon(id, "desk-rail-icon")), `?v=`+Build()+`#`+id+`"`) {
			t.Errorf("нет ссылки на значок Desk %q", id)
		}
	}
	if Icon(`desk-calendar" onclick="alert(1)`, "desk-rail-icon") != "" {
		t.Fatal("неизвестный значок стал разметкой")
	}
	for _, tc := range []struct {
		addr                    string
		panel, calendar, normal bool
	}{
		{"calendar:week", false, true, false}, {"calendar:day", true, false, true}, {"health", false, false, false},
	} {
		scr := Screen{Addr: tc.addr, Items: []Item{{Key: "calendar", Addr: "calendar", Name: "Календарь"}}}
		if tc.panel {
			scr.PanelTitle = "Вкладки"
		}
		doc := renderDeskShellTestScreen(t, scr)
		calendar, normal := 0, 0
		visitDeskShellTestNodes(doc, func(n *html.Node) {
			hidden := false
			for _, attr := range n.Attr {
				if attr.Key == "hidden" {
					hidden = true
				}
			}
			for _, attr := range n.Attr {
				switch attr.Key {
				case "data-desk-menu-toggle":
					normal++
				case "data-calendar-rail-toggle":
					calendar++
					if !hidden || deskShellTestAttr(n, "aria-controls") != "cp-calendar-sources" {
						t.Error("до загрузки календаря кнопка его панели должна быть скрыта")
					}
				}
			}
		})
		if (calendar == 1) != tc.calendar || (normal == 1) != tc.normal || calendar+normal > 1 {
			t.Errorf("%s: кнопок календаря %d, обычных %d", tc.addr, calendar, normal)
		}
	}
}
