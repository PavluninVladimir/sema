package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestSettingsOverviewLeavesRoleNoticeAtBell(t *testing.T) {
	s, st := testServer(t)
	const title = "Роль «Арбитр»: модель не отвечает"
	id, err := s.eng.Notify(&store.Notification{
		Key: "role:Арбитр", Title: title, Source: "core", Level: "warn",
		Actions: []store.NotifyAction{{Kind: "goto", Label: "Открыть модели", Screen: modelsScreen}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, phone := range []bool{false, true} {
		doc, err := s.buildScreenForPhone(settingsOverview, "", "", defaultRows, phone, false)
		if err != nil {
			t.Fatal(err)
		}
		if dump := dumpScreen(doc); strings.Contains(dump, "Ждут решения") || strings.Contains(dump, title) {
			t.Errorf("решение продублировано в настройках, телефон=%v", phone)
		}
		if item := doc.Panel[0]; item.Meta != "" || item.Level != "" {
			t.Errorf("счётчик решений продублирован в обзоре: %+v", item)
		}
	}
	notices, err := s.buildScreen(notifyScreen, "", "", defaultRows)
	if err != nil {
		t.Fatal(err)
	}
	card := docByID(notices, fmt.Sprintf("notify-%d", id))
	if card == nil || card.Subtitle != title {
		t.Fatal("в «Уведомлениях» нет карточки роли")
	}
	if !slices.ContainsFunc(everyAction(*card), func(a Action) bool {
		return a.Label == "Открыть модели" && a.Target == modelsScreen
	}) {
		t.Error("из уведомления нельзя открыть настройку моделей")
	}
	if current, ok := st.OpenNotificationByKey("role:Арбитр"); !ok || current.ID != id {
		t.Fatal("обзор потерял или пересоздал уведомление")
	}
}

func TestInstalledServerModuleOwnsNavigation(t *testing.T) {
	s, _ := testServer(t)
	if err := s.eng.InstallModule(&engine.Module{Name: "servery", Title: "Серверы под присмотром", Instructions: "Серверный модуль"}); err != nil {
		t.Fatal(err)
	}
	open := func(screen string) *Document {
		t.Helper()
		doc, err := s.buildScreen(screen, "", "", defaultRows)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if doc := open(settingsSystem); docByID(doc, "catalog-"+serversScreen) != nil {
		t.Error("серверы всё ещё в каталоге настроек ядра")
	}
	for _, screen := range []string{"modules", "modules@servery"} {
		doc := open(screen)
		row := docByID(doc, "module-servery")
		var actions []Action
		if row != nil {
			actions = everyAction(*row)
		}
		actions = append(actions, doc.ToolbarActions...)
		if !slices.ContainsFunc(actions, func(a Action) bool {
			return a.Target == serversScreen && a.Label == "Настройки серверов"
		}) {
			t.Errorf("%s: у модуля нет перехода к настройкам серверов", screen)
		}
	}
	if doc := open(serversScreen); doc.Active != "modules" || doc.PanelTitle == "Настройки" {
		t.Errorf("серверы открываются в настройках ядра: active=%q panel=%q", doc.Active, doc.PanelTitle)
	}
}
