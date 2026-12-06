package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

// Глазами дизайнера (ux-audit-fixes, группа 8).

// 8.1: в разделе одна залитая кнопка — у самой срочной строки; остальные
// кнопки на месте, переход остаётся кнопкой.
func TestOnePrimaryPerList(t *testing.T) {
	alerts := []Component{
		healthAlert(engine.HealthCard{Key: "queue", Title: "Очередь", Value: "застряло 3", Level: "warn"}),
		healthAlert(engine.HealthCard{Key: "models", Title: "Модели", Value: "отказов 40 %", Level: "bad"}),
		healthAlert(engine.HealthCard{Key: "sent", Title: "Что ушло наружу", Value: "1 секретное", Level: "bad"}),
	}
	shelf := []Component{{Type: "shelf", Title: "Стоит посмотреть", Children: alerts}}
	tidyRows(shelf)
	primary := 0
	for i, r := range shelf[0].Children {
		for _, a := range r.Actions {
			switch a.Style {
			case "primary":
				primary++
				if i != 1 {
					t.Errorf("заливка не у первой самой срочной строки, а у %d", i)
				}
			case "plain":
			default:
				t.Errorf("строка %d: переход потерял кнопку: %+v", i, a)
			}
		}
		if len(toBlock(r).Buttons) != 1 {
			t.Errorf("строка %d: кнопки нет в разметке", i)
		}
	}
	if primary != 1 {
		t.Errorf("залитых кнопок %d, ждали одну", primary)
	}
}

// 8.1 на всех главных экранах: ни в одном разделе не больше одной заливки.
func TestEveryListHasOnePrimary(t *testing.T) {
	s, st := testServer(t)
	for i := 0; i < 4; i++ {
		_, _ = st.PutNotification(&store.Notification{Key: fmt.Sprintf("balance:%d", i), Level: "warn", Title: fmt.Sprintf("Счёт %d", i)})
	}
	for _, screen := range []string{"ask", "inbox", "tasks", "health", "memory", notifyScreen, "files", "settings", serversScreen, modelsScreen} {
		doc, err := s.buildScreen(screen, "", "", 50)
		if err != nil {
			t.Fatal(screen, err)
		}
		var walk func([]Component)
		walk = func(cs []Component) {
			for _, c := range cs {
				if c.Type == "section" || c.Type == "shelf" {
					n := 0
					for _, r := range c.Children {
						for _, a := range r.Actions {
							if a.Style == "primary" && (r.Type == "row" || r.Type == "") {
								n++
								break
							}
						}
					}
					if n > 1 {
						t.Errorf("%s: в разделе «%s» залитых кнопок %d", screen, c.Title, n)
					}
				}
				walk(c.Children)
			}
		}
		walk(doc.Components)
	}
}

// 8.2: в шапках экранов нет разрушительного и сбросов; «Забыть все
// ждущие» и «Вернуть задачи по умолчанию» — в «Опасном».
func TestNoDestructiveInHeaders(t *testing.T) {
	s, st := testServer(t)
	if _, err := st.SaveMemory(&store.Memory{Kind: store.MemFact, Area: "личное", Text: "ждёт решения", Status: store.MemPending}); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []string{"ask", "inbox", "tasks", "health", "memory", notifyScreen, "files", "scripts", "modules", "settings", serversScreen} {
		doc, err := s.buildScreen(screen, "", "", 50)
		if err != nil {
			t.Fatal(screen, err)
		}
		for _, a := range doc.ToolbarActions {
			if a.Style == "destructive" || a.Action == "reset_tasks" || a.Action == "forget_all_pending" {
				t.Errorf("%s: в шапке %q", screen, a.Label)
			}
		}
		// и в ленте разрушительное — только в «Опасном» или в меню строки
		var walk func([]Component, bool)
		walk = func(cs []Component, danger bool) {
			for _, c := range cs {
				inDanger := danger || (c.Type == "section" && c.Style == "danger")
				if c.Type == "button" || c.Type == "section" {
					for _, a := range c.Actions {
						if a.Style == "destructive" && !inDanger && !strings.HasPrefix(a.Target, "$selected") {
							t.Errorf("%s: разрушительная кнопка %q вне «Опасного»", screen, a.Label)
						}
					}
				}
				walk(c.Children, inDanger)
			}
		}
		walk(doc.Components, false)
	}
	for screen, action := range map[string]string{"tasks": "reset_tasks", "memory": "forget_all_pending"} {
		doc, _ := s.buildScreen(screen, "", "", 50)
		found := false
		for _, c := range doc.Components {
			if c.Style == "danger" {
				for _, r := range c.Children {
					for _, a := range r.Actions {
						found = found || a.Action == action
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: %s нет в «Опасном»", screen, action)
		}
	}
}

// 8.4: «Здоровье» говорит о состоянии капсулой у заголовка, а не словом в
// конце подписи.
func TestHealthStatusPill(t *testing.T) {
	s, _ := testServer(t)
	doc := &Document{Heading: "Здоровье", Status: &Badge{Text: "плохо", Level: LevelAlert}}
	markup, err := web.Render(toScreen(doc))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markup), `<span class="pill alert heading-status">плохо</span></h1>`) {
		t.Errorf("капсулы у заголовка нет:\n%s", markup)
	}
	health, err := s.buildScreen("health", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"плохо", "внимание", "в норме"} {
		if strings.HasSuffix(health.Subheading, word) {
			t.Errorf("состояние словом в подписи: %q", health.Subheading)
		}
	}
	if health.Status != nil && (health.Status.Level == "" || health.Status.Text == "") {
		t.Errorf("капсула без слова или уровня: %+v", health.Status)
	}
}

// 8.5: решения пачкой — «все, кроме отмеченных».
func TestBatchDecisionsExceptMarked(t *testing.T) {
	s, st := testServer(t)
	var ids []int64
	for i := 0; i < 3; i++ {
		id, err := st.SaveMemory(&store.Memory{Kind: store.MemFact, Area: "личное", Text: fmt.Sprintf("ждёт %d", i), Status: store.MemPending})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	doc, err := s.buildScreen("memory", "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	sec := findSectionByID(doc.Components, "memory-pending")
	if sec == nil || len(sec.Actions) != 1 || sec.Actions[0].Action != "accept_pending_except" || sec.Actions[0].Target != "$except" {
		t.Fatalf("у ждущих нет «Запомнить все, кроме отмеченных»: %+v", sec)
	}
	if _, err := s.execute(actionRequest{Action: "accept_pending_except", Params: map[string]string{"except": fmt.Sprintf("mem-%d", ids[1])}}); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.PendingMemories()
	if len(pending) != 1 || pending[0].ID != ids[1] {
		t.Errorf("осталась ждать не отмеченная: %+v", pending)
	}
	// разметка: кнопка берёт отметки, но видна без них
	html, _ := web.Render(toScreen(doc))
	i := strings.Index(string(html), `accept_pending_except&#34;`)
	if i < 0 {
		t.Fatalf("кнопки «все, кроме отмеченных» нет в разметке")
	}
	tag := string(html)[strings.LastIndex(string(html[:i]), "<button"):]
	tag = tag[:strings.Index(tag, ">")]
	if !strings.Contains(tag, `hx-include=".row-check input:checked"`) || strings.Contains(tag, "data-bulk") {
		t.Errorf("кнопка «все, кроме отмеченных» нарисована не так: %s", tag)
	}

	// спам: все ждущие письма ящика, кроме отмеченного письма и отправителя
	for i, from := range []string{"a@x.ru", "b@x.ru", "b@x.ru", "c@x.ru"} {
		m := &store.Message{MessageID: fmt.Sprintf("<s%d@x>", i), Account: "проба", FromAddr: from, Subject: "Подарок", Status: store.StatusPending}
		if err := st.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	keepA := ids[3]
	if _, err := s.execute(actionRequest{Action: "confirm_spam_except", Target: "проба",
		Params: map[string]string{"except": fmt.Sprintf("%d,спам-b@x.ru", keepA)}}); err != nil && !strings.Contains(err.Error(), "ящик") {
		t.Logf("перенос в тесте без почты: %v", err)
	}
	left, _ := st.ByStatusAccount(store.StatusPending, "проба", nil, 50)
	stillPending := map[string]int{}
	for _, m := range left {
		stillPending[m.FromAddr]++
	}
	if stillPending["a@x.ru"] != 1 || stillPending["b@x.ru"] != 2 {
		t.Errorf("отмеченные ушли в спам: %v", stillPending)
	}
}
