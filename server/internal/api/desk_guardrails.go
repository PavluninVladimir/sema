package api

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const deskMemorySettings = "settings:memory"
const deskGuardrailsScreen = deskMemorySettings + "~guardrails"

func newMemoryAreaForm() Component {
	return Component{Type: "form", ID: "newarea", Title: "Новая область",
		Caption: "Доступ выдаётся отдельно для выбранного подключения.",
		Fields: []Field{
			{Type: "text", Name: "name", Label: "Имя", Hint: "Например, код:sema"},
			{Type: "text", Name: "title", Label: "Название", Hint: "Например, Сёма · разработка"},
		},
		Submit: &Action{Action: "create_area_form", Label: "Создать область"},
	}
}

func createGuardrailsArea(st *store.Store, name, title string) error {
	name = strings.TrimSpace(strings.ToLower(name))
	title = strings.TrimSpace(title)
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(":_-", r)
	}) {
		return fmt.Errorf("Введите имя области из букв, цифр, двоеточия, дефиса или подчёркивания")
	}
	if strings.ContainsFunc(title, unicode.IsControl) || utf8.RuneCountInString(title) > 120 {
		return fmt.Errorf("Введите название области длиной до 120 символов")
	}
	if title == "" {
		title = name
	}
	return st.CreateMemoryArea(name, title, 90)
}

func deskMemoryRedirect(screen string) string {
	switch screen {
	case "memory~areas", "memory~guardrails":
		return deskMemorySettings + "~guardrails"
	}
	if strings.HasPrefix(screen, "memory~connection:") {
		return deskMemorySettings + strings.TrimPrefix(screen, "memory")
	}
	return screen
}

func (s *Server) buildDeskMemorySettings(doc *Document, tab string) error {
	if !doc.deskLive && !doc.pwaLive {
		return fmt.Errorf("Настройки памяти доступны владельцу онлайн")
	}
	doc.Heading, doc.Layout = "Память", "wide"
	selected := tab
	if strings.HasPrefix(tab, "connection:") {
		selected = "guardrails"
	}
	setSubtabs(doc, deskMemorySettings, selected, []innerTab{
		{Name: "Разбор памяти"},
		{ID: "guardrails", Name: "Guardrails"},
	})
	if selected == "guardrails" {
		return s.deskGuardrails(doc, tab)
	}
	doc.Components = []Component{s.memoryReviewSection(true)}
	return nil
}

// Права принадлежат конкретному подключению. Старый адрес вкладки
// открывает правила, не изменяя сохранённых разрешений.
func (s *Server) deskGuardrails(doc *Document, tab string) error {
	st := s.eng.Store()
	if key, ok := strings.CutPrefix(tab, "connection:"); ok {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			return fmt.Errorf("Откройте подключение из Guardrails")
		}
		consumer, err := st.MemoryConsumerByID(id)
		if err != nil || consumer == nil || consumer.Kind == store.ConsumerChat {
			return fmt.Errorf("Подключение не найдено")
		}
		doc.Heading = consumer.Name
		doc.Components = []Component{backCrumb(deskMemorySettings+"~guardrails", "Guardrails", consumer.Name)}
		areas, err := st.MemoryAreas()
		if err != nil {
			return err
		}
		perms := s.grantMatrix([]*store.MemoryConsumer{consumer}, areas)
		section := Component{Type: "section", Title: "Разрешения"}
		if len(perms.Children) > 0 {
			for j, cell := range perms.Children[0].Cells {
				a := cell.Action
				name := areas[j].Name
				if title := areas[j].Title; title != "" && title != name {
					name = title + " (" + name + ")"
				}
				status := "Доступ закрыт"
				if cell.State == "on" {
					status = "Доступ открыт"
				}
				if cell.State == "out" {
					status = "Доступ открыт. Разрешена передача в облако."
				}
				if cell.State == "off" {
					a.Confirm = fmt.Sprintf("Разрешить доступ к «%s» для %s?", name, consumer.Label())
					a.ConfirmOK = "Разрешить"
				}
				section.Children = append(section.Children, Component{Type: "row", Subtitle: name, Caption: status, Actions: []Action{a}})
			}
		}
		if len(section.Children) == 0 {
			section.Children = []Component{{Type: "text", Text: "Запросов доступа пока нет."}}
		}
		doc.Components = append(doc.Components, section)
		return nil
	}
	s.memoryRules(func(c Component) {
		if c.Type == "section" {
			c.Title = "Правила памяти"
			for _, row := range c.Children {
				for i, action := range row.Actions {
					if action.Action == "$goto" && action.Target == settingsRoot {
						row.Actions[i].Target = modelsScreen
					}
				}
			}
			// Маски можно менять независимо, без ряда длинных кнопок.
			if len(c.Children) > 0 && len(c.Children[0].Actions) > 0 {
				masks := Component{Type: "section", Title: "Маски секретов", ID: "desk-masks", Collapsed: true}
				for _, a := range c.Children[0].Actions {
					a.Label = "Удалить"
					a.Style = "destructive"
					a.Confirm = "Удалить маску? Совпадающие записи больше не будут блокироваться этим правилом."
					a.ConfirmOK = "Удалить"
					masks.Children = append(masks.Children, Component{Type: "row", Subtitle: a.Target, Actions: []Action{a}})
				}
				c.Children[0] = masks
			}
		}
		doc.Components = append(doc.Components, c)
	})
	doc.Components = append(doc.Components, newMemoryAreaForm())
	clients, err := st.MemoryConsumers()
	if err != nil {
		return err
	}
	section := Component{Type: "section", Title: "Модули и агенты"}
	for _, c := range clients {
		if c.Kind == store.ConsumerChat {
			continue
		}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: c.Name, Caption: c.Path, Meta: fmt.Sprintf("Разрешений · %d", len(c.Areas)), Actions: []Action{calendarLink(fmt.Sprintf(deskMemorySettings+"~connection:%d", c.ID), "Разрешения")}})
	}
	if len(section.Children) > 0 {
		doc.Components = append(doc.Components, section)
	}
	return nil
}
