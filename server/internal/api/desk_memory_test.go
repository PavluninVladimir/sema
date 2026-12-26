package api

import (
	"strconv"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskGuardrails(t *testing.T) {
	s, st := testServer(t)
	if items, e := st.MemoryAreas(); e != nil || len(items) != 0 {
		t.Fatal("предустановленные группы", items, e)
	}
	if err := s.eng.CreateArea("маршруты", "Маршруты"); err != nil {
		t.Fatal(err)
	}
	c, e := st.MemoryConsumer(store.ConsumerMCP, "Автотест", "/tmp/demo")
	if e != nil {
		t.Fatal(e)
	}
	open := func(screen string) *Document {
		doc, e := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if e != nil || doc.Active != "settings" || doc.ActivePanel != deskMemorySettings || len(doc.Filters) > 0 {
			t.Fatal(screen, e)
		}
		for _, tab := range doc.Subtabs {
			if strings.Contains(tab.Title, "Област") {
				t.Fatal(tab)
			}
		}
		for _, v := range doc.Components {
			if v.ID == "newarea" || v.Type == "matrix" || strings.Contains(v.Title, "Области") {
				t.Fatal(screen, v.Title)
			}
		}
		return doc
	}
	review := open(deskMemorySettings)
	if len(review.Subtabs) != 2 || review.ActiveSubtab != deskMemorySettings || findByID(review.Components, "memory-review") == nil {
		t.Fatal(review.Subtabs)
	}
	if _, err := s.execute(actionRequest{Action: "save_memory_auto", Screen: deskMemorySettings, desk: true, Params: map[string]string{"auto_above": "85"}}); err != nil {
		t.Fatal(err)
	}
	if form := findByID(open(deskMemorySettings).Components, "memory-auto"); form == nil || form.Fields[0].Value != "85" {
		t.Fatal("Порог не сохранился")
	}
	before := s.eng.MemoryReviewOn()
	if _, err := s.execute(actionRequest{Action: "toggle_memory_review", Screen: deskMemorySettings, desk: true}); err != nil || before == s.eng.MemoryReviewOn() {
		t.Fatal("переключатель разбора", err)
	}
	for _, screen := range []string{"memory~areas", "memory~guardrails", "settings:memory~guardrails"} {
		doc := open(screen)
		if doc.ActiveSubtab != "settings:memory~guardrails" || doc.Screen != doc.ActiveSubtab || doc.Components[0].Title != "Правила памяти" {
			t.Fatal(screen)
		}
	}
	screen := "memory~connection:" + strconv.FormatInt(c.ID, 10)
	for _, grant := range []bool{true, false} {
		doc := open(screen)
		screen = deskMemorySettings + "~connection:" + strconv.FormatInt(c.ID, 10)
		if doc.Screen != screen || doc.Components[0].Actions[0].Target != "settings:memory~guardrails" {
			t.Fatal(doc.Screen, doc.Components[0])
		}
		a := doc.Components[1].Children[0].Actions[0]
		if grant && a.Confirm == "" {
			t.Fatal("нет подтверждения")
		}
		if _, e = s.execute(actionRequest{Action: a.Action, Target: a.Target, desk: true}); e != nil {
			t.Fatal(e)
		}
		after, err := st.MemoryConsumerByID(c.ID)
		if err != nil || after.Has("маршруты") != grant {
			t.Fatal(after, err)
		}
	}
}

func TestDeskMemoryNavigation(t *testing.T) {
	s, _ := testServer(t)
	for _, page := range []string{"memory", "memory:sessions", "memory:graph", "memory:log"} {
		doc, err := s.buildScreenForPhone(page, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		if doc.ActiveSubtab != page || len(doc.Subtabs) != 4 {
			t.Fatal(page, doc.Subtabs)
		}
		for i, title := range []string{"Записи", "Сессии", "Граф", "Журнал"} {
			if doc.Subtabs[i].Title != title {
				t.Fatal(page, doc.Subtabs)
			}
		}
		for _, id := range []string{"memory-review", "memory-auto", "newmask", "desk-masks"} {
			if findByID(doc.Components, id) != nil {
				t.Fatal(page, id)
			}
		}
	}
	for _, tc := range []struct{ query, id, target string }{
		{"", "catalog-settings:memory", deskMemorySettings},
		{"порог уверенности", "set-settings:memory", deskMemorySettings},
		{"Guardrails", "set-settings:memory~guardrails", "settings:memory~guardrails"},
	} {
		doc, err := s.buildScreenForPhone("settings", "", tc.query, 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		row := findByID(doc.Components, tc.id)
		if row == nil || row.Actions[0].Target != tc.target {
			t.Fatal(tc, row)
		}
	}
	// Старая веб-версия сохраняет разбор в записях и отдельный экран областей.
	if err := s.eng.CreateArea("demo", "Пример"); err != nil {
		t.Fatal(err)
	}
	web := &Document{}
	if err := s.buildMemoryScreen(web, "memory", "", 0); err != nil || findByID(web.Components, "memory-auto") == nil || len(web.Subtabs) != 5 || web.Subtabs[1].ID != "memory~areas" {
		t.Fatal(err, web.Subtabs)
	}
	for _, opts := range [][]screenOpt{nil, {deskLayout, func(o *screenOptions) { o.guest = true }}} {
		if _, err := s.buildScreenForPhone("settings:memory~guardrails", "", "", 0, false, false, opts...); err == nil {
			t.Fatal("доступ вне профиля владельца Desk")
		}
	}
}

func TestDeskMemoryOldSettingsLinks(t *testing.T) {
	s, _ := testServer(t)
	change := store.SettingChange{Key: "memory.review"}
	for _, compact := range []bool{false, true} {
		history := s.namedEditRow(&settingsIndex{}, change, compact)
		rows := []Component{history, {Actions: []Action{{Action: "$goto", Target: "memory~areas"}}},
			{Actions: []Action{{Action: "$goto", Target: "memory"}}}}
		deskRows(rows)
		if rows[0].Actions[0].Target != deskMemorySettings || strings.Contains(rows[0].Title+rows[0].Caption, "Записи →") ||
			rows[1].Actions[0].Target != "settings:memory~guardrails" || rows[2].Actions[0].Target != "memory" {
			t.Fatal(rows)
		}
	}
}
