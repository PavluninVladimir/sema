package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const syncScreen = agentsScreen + "~sync"

func (s *Server) buildPersonalChannels(doc *Document) error {
	doc.Layout = "wide"
	doc.Heading = "Синхронизация пространства"
	doc.ToolbarActions = []Action{{Action: "$goto", Target: agentsScreen, Label: "Агенты"}}
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	row := func(title, note string, actions ...Action) {
		add(Component{Type: "row", Title: title, Caption: note, Actions: actions})
	}
	if doc.offline {
		doc.partial = true
		return nil
	}
	counts, err := s.eng.Store().PersonalSyncPreview(context.Background())
	if err != nil {
		return err
	}
	var items []string
	for key, n := range counts {
		items = append(items, fmt.Sprintf("%s · %d", key, n))
	}
	sort.Strings(items)
	row("На этом устройстве", strings.Join(items, "\n"))
	row("Что попадёт на другие устройства", "Проекты, задачи с комментариями и чек-листами, страницы Вики со встроенными схемами и их связи. Изменения и удаления передаются в обе стороны. Почта, календари, файлы, память, ключи и системные задания в этот обмен не входят.")
	f := s.eng.Federation()
	if !f.Enabled() {
		row("Обмен выключен", "Включите «Обмен через агента» на обоих устройствах. В карточке агента разрешите «Обмен».", Action{Action: "$goto", Target: exchangeScreen, Label: "Настроить обмен"})
		return nil
	}
	peers, err := f.Peers()
	if err != nil {
		return err
	}
	links := s.agentLinksFor(doc)
	for _, p := range peers {
		if !p.Active() {
			continue
		}
		title := p.Agent + " · " + p.ID
		state, on := f.PersonalChannel(p.ID)
		_, online := links[p.Agent]
		if !on {
			row(title, "Сверьте отпечаток на втором устройстве · "+p.Fingerprint())
			add(Component{Type: "button", Actions: []Action{{Action: "personal_sync_on", Target: p.ID, Label: "Подключить через агента", Confirm: "Разрешить обмен всеми перечисленными записями с узлом " + p.ID + " через «" + p.Agent + "»? На втором устройстве тоже потребуется подтверждение.", ConfirmOK: "Разрешить обмен"}}})
			continue
		}
		status := "Ожидаем подтверждения или связи со вторым устройством"
		if !online || !s.eng.AgentAllowed(p.Agent, "обмен") {
			status = "Агент недоступен. Изменения остаются на устройстве."
		} else if state.Sent > 0 {
			status = "Последняя успешная отправка · " + time.Unix(state.Sent, 0).Format("02.01 15:04:05")
		}
		if state.Received > 0 {
			status += "\nПоследнее получение изменений · " + time.Unix(state.Received, 0).Format("02.01 15:04:05")
		}
		if state.Conflicts > 0 {
			status += fmt.Sprintf("\nКонфликтов · %d. Локальные версии сохранены.", state.Conflicts)
		}
		row(title, status)
		add(Component{Type: "button", Actions: []Action{{Action: "personal_sync_off", Target: p.ID, Style: "destructive", Label: "Отключить", Confirm: "Прекратить обмен? Полученные записи останутся на устройствах.", ConfirmOK: "Отключить"}}})
	}
	row("Добавить устройство", "Выберите общего агента, обменяйтесь приглашением и сверьте отпечатки на обоих устройствах. Затем вернитесь сюда и подтвердите состав.", fedGo(3))
	row("Проверить подключение", "Подтвердите второе устройство или отзовите доступ.", fedGo(2))
	return nil
}
