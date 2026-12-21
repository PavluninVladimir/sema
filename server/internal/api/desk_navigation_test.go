package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskCleanSettings(t *testing.T) {
	s, _ := testServer(t)
	for _, tc := range []struct{ screen, q string }{{settingsRoot, ""}, {settingsSystem, ""}, {settingsRoot, "серверы"}, {serversScreen, ""}, {notifyScreen, ""}, {notifyScreen + "@servers", ""}, {notifySettingsScreen, ""}} {
		d, err := s.buildScreenForPhone(tc.screen, "", tc.q, 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(d)
		for _, bad := range []string{serversScreen, notifyScreen + "@servers", `"Серверы"`, `"ни одного сервера"`} {
			if strings.Contains(string(raw), bad) {
				t.Errorf("%s: %s", tc.screen, bad)
			}
		}
	}
	d, err := s.buildScreen(settingsSystem, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(d)
	if !strings.Contains(string(raw), serversScreen) {
		t.Error("standalone catalog changed")
	}
	rows := []Component{{Style: "catalog-link", Badges: []Badge{{Level: LevelWarn}, {Level: LevelAlert}, {Level: LevelAlert, Text: "3"}}}}
	deskRows(rows)
	b := rows[0].Badges
	if b[0].Text != "Внимание" || b[1].Text != "Нужно действие" || b[2].Text != "3" {
		t.Fatal(b)
	}
}

// Проверяем живые документы и старые закладки, включая переход через вкладку,
// которая раньше открывала первый раздел группы — управление машинами.
func TestDeskNoServerNavigationWithStoredData(t *testing.T) {
	s, st := testServer(t)
	host := &store.Host{Name: "desk-host-qa", Addr: "127.0.0.1", Port: 22, User: "test"}
	if err := st.SaveHost(host); err != nil {
		t.Fatal(err)
	}
	for _, installed := range []bool{false, true} {
		if installed {
			if err := s.eng.InstallModule(&engine.Module{Name: serverSettingsModule, Title: "Подключённый модуль", Instructions: "Описание"}); err != nil {
				t.Fatal(err)
			}
		}
		pages := []string{settingsRoot, settingsSystem, "settings:система", serversScreen + "@desk-host-qa~rules", serversScreen + "~log:desk-host-qa", "modules", entityAddr(skillsScreen, skillsNew, ""), notifySettingsScreen, notifyScreen + "@servers"}
		if installed {
			pages = append(pages, moduleCodeAddr(serverSettingsModule))
		}
		for _, name := range pages {
			doc, err := s.buildScreenForPhone(name, "", "", 0, false, false, deskLayout)
			if err != nil {
				t.Fatal(name, err)
			}
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{serversScreen, "Настройки серверов", "обход серверов", "имена серверов", "Администрирование", "desk-host-qa", "ни одного сервера", "«Серверы»"} {
				if strings.Contains(string(raw), bad) {
					t.Errorf("%s installed=%v: %s", name, installed, bad)
				}
			}
			if name == settingsSystem && docByID(doc, "catalog-"+storagesScreen) == nil {
				t.Error("потеряны хранилища")
			}
		}
	}
	if got, ok := st.Host(host.Name); !ok || got.Addr != host.Addr || got.User != host.User {
		t.Error("изменилось сохранённое подключение")
	}
	if _, ok := s.eng.Module(serverSettingsModule); !ok {
		t.Error("потерян установленный модуль")
	}
}
