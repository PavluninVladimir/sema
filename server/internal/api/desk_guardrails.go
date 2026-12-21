package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strconv"
	"strings"
)

// Права принадлежат конкретному подключению. Старый адрес вкладки
// открывает правила, не изменяя сохранённых разрешений.
func (s *Server) deskGuardrails(doc *Document, tab string) error {
	memoryTabs(doc, "guardrails", "")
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
		doc.Components = []Component{backCrumb("memory~guardrails", "Guardrails", consumer.Name)}
		areas, err := st.MemoryAreas()
		if err != nil {
			return err
		}
		perms := s.grantMatrix([]*store.MemoryConsumer{consumer}, areas)
		section := Component{Type: "section", Title: "Разрешения"}
		if len(perms.Children) > 0 {
			for j, cell := range perms.Children[0].Cells {
				a := cell.Action
				status := "Доступ закрыт"
				if cell.State == "on" {
					status = "Доступ открыт"
				}
				if cell.State == "out" {
					status = "Доступ открыт. Разрешена передача в облако."
				}
				if cell.State == "off" {
					a.Confirm = fmt.Sprintf("Разрешить доступ к «%s» для %s?", perms.Columns[j], consumer.Label())
					a.ConfirmOK = "Разрешить"
				}
				section.Children = append(section.Children, Component{Type: "row", Subtitle: perms.Columns[j], Caption: status, Actions: []Action{a}})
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
	clients, err := st.MemoryConsumers()
	if err != nil {
		return err
	}
	section := Component{Type: "section", Title: "Модули и агенты"}
	for _, c := range clients {
		if c.Kind == store.ConsumerChat {
			continue
		}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: c.Name, Caption: c.Path, Meta: fmt.Sprintf("Разрешений · %d", len(c.Areas)), Actions: []Action{calendarLink(fmt.Sprintf("memory~connection:%d", c.ID), "Разрешения")}})
	}
	if len(section.Children) > 0 {
		doc.Components = append(doc.Components, section)
	}
	return nil
}
