package web

import (
	"strings"
	"testing"
)

func TestFilesSearchAndStoragesMarkup(t *testing.T) {
	screen := Screen{
		Addr: "files", Owner: "Тест",
		Items:  []Item{{Addr: "settings", Name: "Настройки"}},
		Search: true, SearchQuery: "сверка & + #",
		Filter: "mail", Filters: []Chip{{Addr: "mail", Name: "Из писем"}, {Addr: "docs", Name: "Документы"}},
		MenuButtons: []Button{{Action: "$goto", Target: "settings:storages", Name: "Хранилища"}},
	}
	out, err := Render(screen)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		`class="files-search"`,
		`hx-get="/ui?screen=files&amp;filter=mail"`,
		`hx-get="/ui?screen=files&amp;filter=docs&amp;search=%D1%81%D0%B2%D0%B5%D1%80%D0%BA%D0%B0&#43;%26&#43;%2B&#43;%23"`,
		`files-wide-action"  hx-get="/ui?screen=settings%3Astorages"`,
		`class="row-menu files-narrow-menu"`,
		`centre-launch-labelled`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("файлы: нет %s", want)
		}
	}
	screen.MenuButtons = nil
	out, err = Render(screen)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `files-wide-action`) || strings.Contains(string(out), `/ui?screen=settings%3Astorages`) {
		t.Fatal("шапка добавила действие без разрешения документа")
	}
}

func TestMemoryReturnMarkupDependsOnNavigation(t *testing.T) {
	for _, tc := range []struct {
		name, address string
		panel         []Item
		buttons       int
	}{
		{"owner memory", "memory", []Item{{Addr: "memory", Selected: true}}, 2},
		{"owner graph", "memory:graph", []Item{{Addr: "memory", Selected: true}}, 2},
		{"guest memory", "memory", nil, 0},
		{"review settings", "settings:memory", []Item{{Addr: "memory", Selected: true}}, 0},
		{"wiki", "tasks:personal~wiki", []Item{{Addr: "memory", Selected: false}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Render(Screen{Addr: tc.address, Panel: tc.panel})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(string(out), "data-memory-return hidden"); got != tc.buttons {
				t.Errorf("кнопок возврата %d, ожидали %d", got, tc.buttons)
			}
		})
	}
}
