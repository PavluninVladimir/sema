package api

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Экраны, пришедшие в main параллельно с аудитом (почтовый клиент,
// календарь), держат те же правила (ux-audit-fixes 12): обратный путь —
// строкой crumb, а не кнопкой шапки; разрушительное — только в «···» шапки
// и с ConfirmOK; текст для людей — не моноширинным полем code; пустое место
// объясняет себя.
func TestNewScreensFollowAuditRules(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveMailDraft(store.MailDraft{ID: "черновик", Account: "проба", Subject: "Счёт"}, ""); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(24 * time.Hour).Truncate(time.Hour)
	if err := st.SaveCalendarEvent(calendar.Event{ID: "событие", Calendar: "local", Title: "Планёрка",
		Zone: "Europe/Moscow", Start: start.UTC(), End: start.Add(time.Hour).UTC()}); err != nil {
		t.Fatal(err)
	}
	day := start.Format(time.DateOnly)
	screens := []string{mailClientScreen + "drafts", mailClientScreen + "sent", mailClientScreen + "new",
		mailClientScreen + "draft~черновик", mailClientScreen + "folders",
		calendarScreen, "calendar:month", "calendar:google", "calendar:new~" + day, "calendar:event~событие"}
	var walk func(screen string, cs []Component)
	walk = func(screen string, cs []Component) {
		for _, c := range cs {
			for _, a := range append(append([]Action{}, c.Actions...), c.Menu...) {
				if a.Style == "destructive" {
					t.Errorf("%s: «%s» разрушительное на виду, а не в «···» шапки", screen, a.Label)
				}
			}
			if c.Submit != nil && c.Submit.Style == "destructive" {
				t.Errorf("%s: форма с разрушительной кнопкой", screen)
			}
			for _, f := range c.Fields {
				if f.Type == "code" {
					t.Errorf("%s: поле «%s» моноширинное (code) — текст для людей идёт полем textarea", screen, f.Label)
				}
			}
			if c.Style == "empty" && strings.TrimSpace(c.Caption) == "" {
				t.Errorf("%s: пустое место «%s» не объясняет себя", screen, c.Subtitle)
			}
			walk(screen, c.Children)
		}
	}
	for _, screen := range screens {
		doc, err := s.buildScreen(screen, "", "", 0)
		if err != nil {
			t.Fatalf("%s: %v", screen, err)
		}
		for _, a := range doc.ToolbarActions {
			if strings.HasPrefix(a.Label, "‹") || a.Style == "destructive" {
				t.Errorf("%s: в шапке «%s» — обратный путь идёт строкой crumb, разрушительное в «···»", screen, a.Label)
			}
		}
		primaries := 0
		for _, a := range doc.ToolbarActions {
			if a.Style == "primary" {
				primaries++
			}
		}
		if primaries > 1 {
			t.Errorf("%s: в шапке %d заливки", screen, primaries)
		}
		for _, a := range doc.ToolbarMenu {
			if a.Style == "destructive" && (a.Confirm == "" || a.ConfirmOK == "") {
				t.Errorf("%s: «%s» без Confirm и ConfirmOK", screen, a.Label)
			}
		}
		walk(screen, doc.Components)
	}
	// у черновика и события удаление есть — в «···»
	for _, screen := range []string{mailClientScreen + "draft~черновик", "calendar:event~событие"} {
		doc, _ := s.buildScreen(screen, "", "", 0)
		found := false
		for _, a := range doc.ToolbarMenu {
			found = found || a.Style == "destructive"
		}
		if !found {
			t.Errorf("%s: удаления нет в «···» шапки", screen)
		}
	}
}
