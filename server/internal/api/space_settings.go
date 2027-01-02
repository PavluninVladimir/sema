package api

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const spaceSettingsPrefix = agentsScreen + "~space-"

type spaceAgent struct {
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Exchange bool   `json:"exchange"`
	Allowed  int    `json:"allowed"`
	Total    int    `json:"total"`
}

func (s *Server) spaceAgents(links map[string]string) ([]spaceAgent, error) {
	aa, err := s.eng.Store().Agents()
	if err != nil {
		return nil, err
	}
	var list []spaceAgent
	for _, a := range aa {
		if a.State != store.AgentOK || engine.AgentRole(a) != engine.RoleResident {
			continue
		}
		_, up := links[a.Name]
		n, total, _ := agentCaps(a)
		list = append(list, spaceAgent{a.Name, up, s.eng.AgentAllowed(a.Name, "обмен"), n, total})
	}
	return list, nil
}

func (s *Server) spaceSettings(doc *Document, screen string) error {
	doc.Layout = "read"
	doc.Heading = "Обмен через агента"
	goTo := func(addr, label string) Action { return Action{Action: "$goto", Target: addr, Label: label} }
	doc.ToolbarActions = []Action{goTo(exchangeScreen, "К обмену")}
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	row := func(title, note string, buttons ...Action) {
		add(Component{Type: "row", Layout: "wide", Subtitle: title, Caption: note, Actions: buttons})
	}
	if doc.offline {
		doc.partial = true
		return nil
	}
	tab := strings.TrimPrefix(screen, spaceSettingsPrefix)
	switch tab {
	case "profile", "profile-state", "profile-peer":
		return s.spaceProfile(doc, screen)
	case "memory-copies":
		if !doc.modelControlLive || doc.guest {
			return store.ErrFederation
		}
		doc.Heading = "Копии памяти папок"
		return s.folderMemoryCopyOptions(doc)
	case "mail", "mail-pending":
		return s.spaceMailPage(doc, screen == spacePending)
	case "modes":
		doc.Heading = "Подключение и синхронизация"
		row("Подключённые устройства", "Проверьте связь и разрешения.", goTo(spaceSettingsPrefix+"devices", "Устройства"))
		row("Синхронизация", "Проекты, задачи и Вики на обоих устройствах. Изменения и удаления передаются в обе стороны.", goTo(spaceSettingsPrefix+"choose", "Проверить состав"))
		row("Копии памяти папок", "Разрешения на отправку и приём подтверждённых записей.", goTo(folderMemoryCopyScreen, "Настроить"))
		return nil
	case "devices":
		return s.spaceDevices(doc)
	case "reset":
		return s.spaceResetPreview(doc)
	case "reset-done":
		doc.Heading = "Права отозваны"
		row("Обмен остановлен", "Записи сохранены. Чтобы снова дать доступ, выберите нужные права вручную.", goTo(spaceSettingsPrefix+"rights", "Проверить права"))
		return nil
	case "calendar":
		doc.Heading = "Приватность и календарь"
		for _, c := range s.agendaControls() {
			add(c)
		}
		return nil
	case "code":
		doc.Heading = "Заметки разработки"
		add(Component{Type: "form", ID: "development-enabled", Title: "Обмен заметками", Style: formRows, Fields: []Field{s.settingField(engine.DevelopmentEnabled.Key, "development_enabled", "Разрешить обмен", "Только для выбранных проектов. При отключении правила сохраняются.", "")}, Submit: &Action{Action: "set_development_enabled", Label: "Сохранить"}})
		c, err := s.developmentSection()
		if err == nil {
			add(c)
		}
		return err
	case "rights":
		doc.Heading = "Права агентов"
		doc.Subheading = "Разрешения действуют только в этом пространстве. Для памяти дополнительно выбираются области данных."
		aa, err := s.eng.Store().Agents()
		if err != nil {
			return err
		}
		for _, a := range aa {
			if a.State != store.AgentOK || engine.AgentRole(a) != engine.RoleResident {
				continue
			}
			s.agentCapabilities(func(c Component) {
				if c.ID != "agent-caps" {
					return
				}
				c.Title = a.Name
				if a.Name == localSpaceAgent {
					c.Title = "Этот Mac"
				}
				for i := range c.Children {
					r := &c.Children[i]
					if label, ok := map[string]string{"код": "Работа с кодом", "память": "Память", "обмен": "Обмен данными", "уведомления": "Уведомления", "поручения": "Поручения"}[r.Subtitle]; ok {
						r.Subtitle = label
						if strings.HasPrefix(r.Caption, "разрешена") || strings.HasPrefix(r.Caption, "не разрешена") {
							r.Caption = ""
						}
					}
				}
				add(c)
			}, a)
		}
		row("Подключения и журнал", "Проверить связь, добавить или отключить агента.", goTo(agentsScreen, "Открыть"))
		row("Сброс доступа", "Отключить разрешения агентов этого пространства и остановить обмен.", goTo(spaceSettingsPrefix+"reset", "Отозвать все права…"))
		return nil
	}
	f := s.eng.Federation()
	links := s.agentLinksFor(doc)
	agents, err := s.spaceAgents(links)
	if err != nil {
		return err
	}
	ready := false
	for _, a := range agents {
		if a.Online && a.Exchange {
			ready = true
		}
	}
	if screen == exchangeScreen {
		doc.ToolbarActions = nil
		doc.Heading = "Связь с другой Сёмой"
		if f.Enabled() {
			doc.Subheading = "Обмен включён. Состав данных и права каждого устройства настраиваются отдельно."
		} else {
			doc.Subheading = "Обмен выключен. Для работы только на этом Mac ничего включать не нужно."
		}
		if !ready {
			row("1. Разрешите агенту обмен", "Откройте права подключённого агента и выберите «Обмен данными».", goTo(spaceSettingsPrefix+"rights", "Проверить права"))
		}
		if ready || f.Enabled() {
			add(Component{Type: "form", ID: "federation-switch", Style: formRows, Title: "Обмен между устройствами", Fields: []Field{s.settingField(engine.FederationEnabled.Key, "federation", "Разрешить обмен", "При повторном включении ранее разрешённые связи могут возобновиться.", "")}, Submit: &Action{Action: "set_federation", Label: "Сохранить"}})
		} else {
			row("2. Подключите второе устройство", "После выдачи права включите обмен на обоих устройствах и подтвердите связь.")
		}
		if ready && f.Enabled() {
			row("Подключить другую Сёму", "Выберите устройство, доступное через агента.", goTo(spaceSettingsPrefix+"devices", "Выбрать устройство"))
			row("Подключённые устройства", "Проверьте или отзовите подтверждение.", goTo(fedAddr("2"), "Устройства"))
		}
		if ready && f.Enabled() {
			row("Синхронизация", "Выберите устройство и проверьте, какие данные будут синхронизироваться.", goTo(spaceSettingsPrefix+"choose", "Проверить состав"))
		}
		return nil
	}
	doc.Heading = "Кому передать данные?"
	doc.Subheading = "Шаг 1 из 3 · Выберите подтверждённое устройство. До подтверждения данные останутся здесь."
	if !f.Enabled() || !ready {
		row("Нет доступных получателей", "Проверьте право «Обмен» и подключение второй Сёмы.", goTo(exchangeScreen, "Настроить связь"))
		return nil
	}
	peers, err := f.Peers()
	if err != nil {
		return err
	}
	for _, p := range peers {
		if !p.Active() || !availableForExchange(links, p.Agent, s.eng.AgentAllowed(p.Agent, "обмен")) {
			continue
		}
		name := p.Address
		if name == "" {
			name = p.ID
		}
		if tab == "choose" {
			row(name, "Через "+p.Agent, goTo(spaceSettingsPrefix+"review-"+p.ID, "Выбрать"))
			continue
		}
		if tab != "review-"+p.ID {
			continue
		}
		doc.Heading = "Что будет синхронизироваться?"
		doc.Subheading = "Шаг 2 из 3 · " + name + " · через " + p.Agent
		doc.ToolbarActions = []Action{goTo(spaceSettingsPrefix+"choose", "К выбору устройства")}
		counts, err := s.eng.Store().PersonalSyncPreview(context.Background())
		if err != nil {
			return err
		}
		var labels []string
		for k := range counts {
			labels = append(labels, k)
		}
		sort.Strings(labels)
		var rows []Component
		for _, k := range labels {
			rows = append(rows, Component{Type: "row", Subtitle: k, Meta: fmt.Sprint(counts[k])})
		}
		add(Component{Type: "section", Title: "Записи на этом Mac", Children: rows})
		row("Вне синхронизации", "Почта, календари, файлы, память, модели и ключи. Загрузка почты и управление моделями настраиваются отдельно.")
		row("Сверьте отпечаток на втором устройстве", p.Fingerprint())
		if _, on := f.PersonalChannel(p.ID); on {
			row("На этом Mac уже разрешено", "Проверьте статус или отключите синхронизацию.", goTo(syncScreen, "Статус"))
			return nil
		}
		add(Component{Type: "button", Actions: []Action{{Action: "personal_sync_on", Target: p.ID, Label: "Перейти к подтверждению", Style: "primary", Confirm: "Шаг 3 из 3. Синхронизировать все проекты, задачи и страницы Вики с «" + name + "» через " + p.Agent + "? Изменения и удаления будут передаваться в обе стороны после разрешения на обоих устройствах.", ConfirmOK: "Разрешить синхронизацию"}}})
		return nil
	}
	if len(doc.Components) == 0 {
		row("Нет подтверждённых устройств", "Подключите другую Сёму или проверьте доступ агента.", goTo(exchangeScreen, "Проверить связь"))
	}
	return nil
}
