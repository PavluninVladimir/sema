package api

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Меню повторного экрана читается из кэша — не больше пяти запросов к базе
// на меню, — а изменение в хранилище и действие человека счётчик обновляют
// (ux-audit-fixes 9.4).
func TestMenuCountersCached(t *testing.T) {
	s, st := testServer(t)
	s.menu.on = true
	menuSQL := func() (int, *Document) {
		tm := &screenTiming{start: time.Now(), sql: store.TraceSQL()}
		doc, err := s.buildScreenForPhone("tasks", "", "", 0, false, false, timedBy(tm))
		tm.stop()
		if err != nil {
			t.Fatal(err)
		}
		return tm.menuSQL, doc
	}
	badge := func(doc *Document) string {
		for _, sc := range doc.Screens {
			if sc.ID == notifyScreen {
				return sc.Badge
			}
		}
		return "?"
	}
	first, _ := menuSQL()
	again, doc := menuSQL()
	t.Logf("меню: первый экран %d запросов, повторный %d", first, again)
	if again > 5 {
		t.Errorf("повторный экран: меню %d запросов, ждали не больше пяти", again)
	}
	if b := badge(doc); b != "" {
		t.Fatalf("счётчик уведомлений до записи: %q", b)
	}
	// хранилище сказало «Уведомления изменились» — счётчик новый
	if _, err := st.PutNotification(&store.Notification{Key: "ssh:1", Source: "core", Level: "warn",
		Title: "команда ждёт", Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh", Label: "Выполнить"}}}); err != nil {
		t.Fatal(err)
	}
	if _, doc = menuSQL(); badge(doc) != "1" {
		t.Errorf("после новой записи счётчик %q, ждали 1", badge(doc))
	}
	// настройка пишется мимо сигналов хранилища: до сброса меню её не
	// видит, после сброса (так делает каждое действие человека) — видит
	tabs := func(doc *Document) int { return len(doc.PhoneTabs) }
	_, doc = menuSQL()
	before := tabs(doc)
	if err := st.SetSetting("menu.tabs", "inbox"); err != nil {
		t.Fatal(err)
	}
	if _, doc = menuSQL(); tabs(doc) != before {
		t.Fatalf("кэш не держит: вкладок %d, было %d", tabs(doc), before)
	}
	s.dropMenu()
	if _, doc = menuSQL(); tabs(doc) == before {
		t.Errorf("после сброса вкладок по-прежнему %d", tabs(doc))
	}
}
