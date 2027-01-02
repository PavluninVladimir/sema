package web

import (
	"strings"
	"testing"
)

func TestHealthParityMarksAPIColumnsAndSettings(t *testing.T) {
	blocks := []Block{
		{Kind: "таблица", ID: "desk-api", Title: "Скорость API",
			Columns:  []string{"Запрос", "Вызовы", "Медиана", "95-й процентиль", "Максимум"},
			Children: []Block{{Kind: "текст", Text: "Пока нет завершённых запросов"}}},
		{Kind: "таблица", ID: "other", Title: "Другая таблица"},
	}
	out, err := Render(Screen{Addr: "health", Items: []Item{{Addr: "settings", Name: "Настройки"}}, Blocks: blocks})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		`data-desk-api`, `class="table-empty" colspan="5"`,
		`centre-launch-labelled`, `aria-label="Настройки"`, `<span aria-hidden="true">Настройки</span>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("в диагностике нет %q", want)
		}
	}
	if strings.Count(s, "data-desk-api") != 1 {
		t.Fatal("оформление API применено к посторонней таблице")
	}
}

func TestAgentDisclosuresKeepLabelsAndLazyContent(t *testing.T) {
	out, err := Render(Screen{Addr: "settings:agents", Panel: []Item{{Kind: "note", Name: "Разработка доступна в приложении на Mac"}}, Blocks: []Block{
		{Kind: "раздел", ID: "agents-how", Title: "Как это устроено", Collapsed: true},
		{Kind: "раздел", ID: "rare", Title: "Тонкая настройка", Fragment: "rare", Style: "fine", Meta: "всё по умолчанию"},
		{Kind: "раздел", ID: "agents-log", Title: "Журнал агентов", Fragment: "agents-log", Caption: "По всем агентам", Open: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Count(s, `class="desk-fold-state" aria-hidden="true"`) != 3 {
		t.Fatal("не все раскрытия получили видимую подпись при сохранении нативного summary")
	}
	for _, want := range []string{
		`<p class="panel-note">Разработка доступна в приложении на Mac</p>`, `<span>Показать</span><span>Скрыть</span>`,
		`class="fine-state">всё по умолчанию`, `class="desk-fold-note">По всем агентам`, `data-fragment="agents-log"`,
		`id="body-agents-log" aria-live="polite"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("в разделе агентов нет %q", want)
		}
	}
}
