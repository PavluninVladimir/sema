package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Та же база и те же экраны, что на стенде tools/desk-preview.
// Сравниваем контракт до нативной отрисовки и генерации HTML. Это отдельная
// проверка от визуального сравнения и от тестов выполнения команд.
func TestDeskAndPWAScreens(t *testing.T) {
	s, st := testServer(t)
	seed := seedDeskWorkspace(t, st)
	s.eng.AdoptClientTimezone(seed.zone.String())
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "сверка")
	if err != nil {
		t.Fatal(err)
	}
	screens := []string{
		"calendar:week", "agenda", "inbox", personalScreen, wikiScreen, fmt.Sprintf("chat:%d", seed.chat),
		"memory", "memory:graph", seed.memoryNodes[0], "files", modelsScreen, "settings:agents", "health", notifyScreen,
		seed.messageScreens[1], "mail-client:new", deskFoldersPage, "mail-client:drafts",
		"calendar:month", "calendar:year", "calendar:new", "calendar:event~demo-meeting-1", "tasks:personal~new", "tasks:personal~new@" + seed.project,
		"tasks:personal~wiki:view:demo-wiki", "tasks:personal~wiki:edit:demo-wiki", "memory~areas",
		"settings:models~list", "settings:models~providers", "settings:agents~gateway", "settings:access",
		"settings:system~monitor", "scripts", "modules", "skills", "queue", "settings", "setup",
	}
	for _, id := range screens {
		t.Run(id, func(t *testing.T) {
			if id == "setup" {
				// Только последняя пара экранов работает на чистой установке.
				if err := st.SaveAccounts(nil); err != nil {
					t.Fatal(err)
				}
			}
			desk, err := s.buildScreenForPhone(id, "", "", 0, false, false, deskLayout)
			if err != nil {
				t.Fatal(err)
			}
			var pwa *Document
			if pwaCalendarScreen(id) {
				// После загрузки HTML календарь берёт рабочую модель из отдельной ручки.
				req := asBrowser("GET", "/api/pwa/calendar?screen="+url.QueryEscape(id), "", session)
				req.Header.Set("X-Sema-TZ", seed.zone.String())
				res := serve(s, req)
				if res.Code != 200 {
					t.Fatal(res.Code)
				}
				if err := json.Unmarshal(res.Body.Bytes(), &pwa); err != nil {
					t.Fatal(err)
				}
			} else {
				req := asBrowser("GET", "/ui?screen="+url.QueryEscape(id), "", session)
				pwa, err = s.buildScreenForPhone(id, "", "", 0, false, false, s.webViewerOpts(req)...)
				if err != nil {
					t.Fatal(err)
				}
				s.pwaPersonalView(pwa)
				// Desk получает содержимое сразу, HTML запрашивает при раскрытии.
				pwa.Components = append(pwa.Components, pwa.rare...)
			}
			if desk.Heading == "" || desk.Heading != pwa.Heading || desk.Screen != pwa.Screen {
				t.Fatalf("адрес и заголовок: %q %q / %q %q", desk.Screen, desk.Heading, pwa.Screen, pwa.Heading)
			}
			if base, project, _ := strings.Cut(id, "@"); base == personalScreen+"~new" {
				want := personalScreen + wikiScope(project)
				if desk.ActivePanel != want || pwa.ActivePanel != want || len(desk.Panel) == 0 || !reflect.DeepEqual(desk.Panel, pwa.Panel) {
					t.Errorf("навигация новой задачи: ожидается %q, Desk %q (%d пунктов), PWA %q (%d пунктов)", want, desk.ActivePanel, len(desk.Panel), pwa.ActivePanel, len(pwa.Panel))
				}
			}
			deskAgentPanel := id == agentsScreen || id == agentsScreen+"~gateway"
			if deskAgentPanel {
				if desk.ActivePanel != "" || len(desk.Panel) != 0 || desk.PanelTitle != "" || desk.PanelKind != "" || pwa.ActivePanel != settingsSystem {
					t.Errorf("панель агентов: Desk %q (%d пунктов), PWA %q", desk.ActivePanel, len(desk.Panel), pwa.ActivePanel)
				}
			} else if desk.ActivePanel != pwa.ActivePanel {
				t.Errorf("активная панель: Desk %q, PWA %q", desk.ActivePanel, pwa.ActivePanel)
			}
			if desk.ActiveTab != pwa.ActiveTab || desk.ActiveSubtab != pwa.ActiveSubtab ||
				!slices.Equal(desk.Tabs, pwa.Tabs) || !slices.Equal(desk.Filters, pwa.Filters) ||
				!reflect.DeepEqual(desk.Composer, pwa.Composer) || !reflect.DeepEqual(desk.OptionSets, pwa.OptionSets) {
				t.Error("разные вкладки, фильтры, выбор, поле ввода или варианты моделей")
			}
			left, right := deskControls(t, id, desk), deskControls(t, id, pwa)
			// В приложении на Mac доступ и подключения открываются из карточки пространства, секреты — из хранилища.
			// Веб сохраняет системный каталог и обратный путь из раздела агентов.
			var browserLinks []string
			switch {
			case id == settingsRoot:
				browserLinks = []string{secretsScreen, agentCAScreen, agentsScreen}
			case deskAgentPanel:
				browserLinks = []string{settingsSystem}
			}
			for _, target := range browserLinks {
				key := "$goto → " + target
				if !right[key] || left[key] {
					t.Errorf("переход к %s должен остаться только в PWA", target)
				}
				delete(right, key)
			}
			for _, key := range slices.Sorted(maps.Keys(left)) {
				if !right[key] {
					t.Errorf("только Desk: %s", key)
				}
			}
			for _, key := range slices.Sorted(maps.Keys(right)) {
				if !left[key] {
					t.Errorf("только PWA: %s", key)
				}
			}
		})
	}
}

// Новый объект получает собственный идентификатор при каждом открытии формы.
// Ревизии сохранённых объектов и все адреса переходов сравниваются как есть.
var unusedDraftID = regexp.MustCompile(`^[A-Z2-7]{26}([.~]0)$`)

func deskControls(t *testing.T, screen string, d *Document) map[string]bool {
	t.Helper()
	wire, err := json.Marshal([]any{d.Components, d.ToolbarActions, d.ToolbarMenu, d.HeaderSelects, d.Composer})
	if err != nil {
		t.Fatal(err)
	}
	var root any
	if err = json.Unmarshal(wire, &root); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch node := v.(type) {
		case []any:
			for _, child := range node {
				walk(child)
			}
		case map[string]any:
			if action, ok := node["action"].(string); ok && action != "" {
				target, _ := node["target"].(string)
				switch {
				case screen == "calendar:new" && action == "calendar_save",
					screen == "mail-client:new" && (action == "mail_draft_save" || action == "mail_draft_send"),
					(screen == "tasks:personal~new" || strings.HasPrefix(screen, "tasks:personal~new@")) && action == "personal_save":
					target = unusedDraftID.ReplaceAllString(target, "new$1")
				case screen == deskFoldersPage && action == "desk_refresh_folders":
					action = "refresh"
				case screen == notifyScreen && (action == "$desk_alerts" || action == "$push"):
					action = "enable-notifications"
				case screen == notifyScreen && action == "$push_later",
					screen == "settings" && action == "$goto" && target == serversScreen,
					screen == "settings:models~providers" && action == "$goto" && target == deskClientsScreen,
					pwaCalendarPlanScreen(screen) && action == pwaCalendarPlanAction:
					// Отложенный запрос браузера, администрирование сервера, локальные
					// программы и план дня (его кнопку рисует сам GPUI).
					return
				}
				out[action+" → "+target] = true
			}
			if name, ok := node["name"].(string); ok && name != "" {
				if screen == "mail-client:new" && name == "desk_files" {
					name = "files"
				}
				// Для смены ящика HTML всегда содержит скрытое поле подписи.
				// В приложении на Mac оно появляется только при выбранной подписи.
				if !(screen == "mail-client:new" && name == "signature" && node["type"] == "mail-format" && node["value"] == nil) {
					out[fmt.Sprintf("поле %s = %v", name, node["value"])] = true
				}
			}
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(root)
	return out
}
