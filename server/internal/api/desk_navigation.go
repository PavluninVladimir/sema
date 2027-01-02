package api

import (
	"slices"
	"strings"
)

func withoutServerSource(options []string) []string {
	return slices.DeleteFunc(options, func(label string) bool { return label == "Серверы" })
}

// Не публикуем ссылки на управление SSH. Сохраняем историю, сведения
// о запрошенных правах и действующие настройки подключений.
func deskNavigation(doc *Document) {
	doc.Tabs = slices.DeleteFunc(doc.Tabs, func(f Filter) bool { return f.ID == notifyScreen+"@servers" })
	doc.ToolbarActions = deskLinks(doc.ToolbarActions)
	doc.ToolbarMenu = deskLinks(doc.ToolbarMenu)
	deskRows(doc.Components)
}

func deskLinks(actions []Action) []Action {
	return slices.DeleteFunc(actions, func(a Action) bool {
		return a.Action == "$goto" && baseScreen(a.Target) == serversScreen
	})
}

func deskRows(rows []Component) {
	for i := range rows {
		row := &rows[i]
		row.Actions = deskLinks(row.Actions)
		row.Menu = deskLinks(row.Menu)
		for j := range row.Actions {
			a := &row.Actions[j]
			if a.Action != "$goto" {
				continue
			}
			if a.Target == "memory~areas" {
				a.Target, a.Label = deskMemorySettings+"~guardrails", "Guardrails"
			}
			if a.Target == "memory" && strings.HasPrefix(row.ID, "правка-") {
				a.Target = deskMemorySettings
				const old = "Память → Записи → Разбор памяти"
				const current = "Память → Разбор памяти"
				row.Title = strings.ReplaceAll(row.Title, old, current)
				row.Caption = strings.ReplaceAll(row.Caption, old, current)
			}
		}
		if row.Style == "catalog-link" {
			for j, b := range row.Badges {
				if b.Text != "" {
					continue
				}
				switch b.Level {
				case LevelAlert:
					row.Badges[j].Text = "Нужно действие"
				case LevelWarn:
					row.Badges[j].Text = "Внимание"
				default:
					row.Badges[j].Text = "Сведения"
				}
			}
		}
		if strings.HasPrefix(row.ID, "grant-ssh-") {
			row.Caption = "Модуль запрашивает доступ по SSH. Закрытый ключ останется в хранилище."
			if row.Toggle == "" {
				row.Caption = "Подключение не настроено. Выдать доступ по SSH нельзя."
			}
		}
		if row.ID == "modules-limits" {
			for j, f := range row.Fields {
				if f.Name == "task_timeout" {
					row.Fields[j].Hint = "Максимальное время выполнения одной задачи модуля."
				}
			}
		}
		if row.ID == "addmodule" {
			for j, f := range row.Fields {
				if f.Name == "source" {
					row.Fields[j].Hint = "Вставьте манифест и код модуля."
				}
			}
		}
		if row.ID == "handy" {
			for j, c := range row.Children {
				if c.Style == "empty" {
					row.Children[j].Caption = "Часто используемые настройки появятся здесь автоматически."
				}
			}
		}
		deskRows(row.Children)
	}
}

func hiddenDeskSetting(addr string) bool {
	switch baseScreen(addr) {
	case serversScreen, secretsScreen, agentsScreen, agentCAScreen:
		return true
	}
	return false
}

func deskSettingsWords(words string) string {
	words = strings.ReplaceAll(words, synonyms[secretsScreen], "")
	return strings.ReplaceAll(words, synonyms[serversScreen], "")
}

// У карточки пространства свой заголовок и возврат. Каталог общих
// настроек не должен предлагать второй вход, в том числе из «Недавних».
func spaceAgentNavigation(doc *Document, screen string) {
	isAgent := func(target string) bool {
		base := baseScreen(target)
		return base == agentsScreen || base == agentCAScreen
	}
	if isAgent(screen) {
		doc.Panel = nil
		doc.PanelTitle, doc.PanelKind, doc.ActivePanel = "", "", ""
		doc.Components = slices.DeleteFunc(doc.Components, func(c Component) bool {
			return c.Type == "crumb" && len(c.Actions) == 1 && !isAgent(c.Actions[0].Target)
		})
		return
	}
	strip := func(actions []Action) []Action {
		return slices.DeleteFunc(actions, func(a Action) bool { return a.Action == "$goto" && isAgent(a.Target) })
	}
	doc.ToolbarActions = strip(doc.ToolbarActions)
	doc.ToolbarMenu = strip(doc.ToolbarMenu)

	clean := func(rows []Component) []Component {
		return slices.DeleteFunc(rows, func(c Component) bool {
			// Отдельные строки перехода не оставляем без действия.
			return len(c.Actions) == 1 && c.Actions[0].Action == "$goto" && isAgent(c.Actions[0].Target) && len(c.Children) == 0 && (c.Style == "catalog-link" || c.Type == "crumb" || c.Type == "row" && strings.HasPrefix(screen, "settings"))
		})
	}
	var visit func([]Component) []Component
	visit = func(rows []Component) []Component {
		rows = clean(rows)
		for i := range rows {
			c := &rows[i]
			c.Actions = strip(c.Actions)
			c.Menu = strip(c.Menu)
			c.Children = visit(c.Children)
		}
		return rows
	}
	doc.Components = visit(doc.Components)
}
