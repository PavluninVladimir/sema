package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	spaceProfileScreen = spaceSettingsPrefix + "profile"
	spaceProfileState  = spaceSettingsPrefix + "profile-state"
	spaceProfilePeer   = spaceSettingsPrefix + "profile-peer"
)

func (s *Server) spaceProfile(doc *Document, screen string) error {
	doc.Heading = "Управление пространством"
	doc.ToolbarActions = nil
	links := s.agentLinksFor(doc)
	_, paired := s.eng.Store().Agent(localSpaceAgent)
	state := &spaceExchange{
		Paired: paired, Connected: len(links) != 0, Listen: s.eng.AgentListen(),
		ProfileStatus: "На этом Mac",
	}
	doc.SpaceExchange = state
	selected := s.eng.SelectedProfilePeer()
	active := s.eng.RemoteProfilePeer()
	state.ProfilePeer = active
	state.ProfileSelected = selected != ""
	if selected != "" {
		state.ProfileStatus = "Нет связи · на этом Mac"
	}
	if active != "" {
		state.ProfileStatus = "На сервере"
	}
	if screen == spaceProfilePeer || screen == spaceProfileState && active == "" {
		return nil
	}
	devices, _ := s.discoverSpaceDevices(context.Background())
	peers, err := s.eng.Federation().Peers()
	if err != nil {
		return err
	}
	for _, p := range peers {
		if p.ID == active {
			for _, d := range devices {
				if d.Address == p.Address {
					state.ProfileStatus = "На сервере " + d.Name
					break
				}
			}
			break
		}
	}
	if screen == spaceProfileState {
		return nil
	}
	doc.Heading = "Передать управление на сервер"
	doc.Subheading = state.ProfileStatus
	doc.Components = append(doc.Components, Component{Type: "text", Text: "Откроются данные выбранного устройства. Уже созданные записи остаются на своих устройствах. Если сервер станет недоступен, Сёма откроет данные этого Mac."})
	if selected != "" {
		confirm := "Открыть данные этого Mac? Данные на сервере останутся на сервере."
		if enabled, _ := s.eng.FullProfileStatus(); enabled {
			confirm = "Вернуть управление на этот Mac? Сёма сверит рабочую копию, затем удалит с сервера переданные этим профилем записи и файлы, включая почту и вложения, календари, задачи, Вики, проекты, чаты, память, настройки, переносимые секреты, граф и исходники. При конфликте или потере связи возврат потребует повторного запуска."
		}
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{{
			Action: "space_profile_select", Label: "Вернуть управление на этот Mac",
			Confirm: confirm, ConfirmOK: "Вернуть управление",
		}}})
	}
	for _, d := range devices {
		var action Action
		current := false
		for _, p := range peers {
			if p.Address != d.Address || p.Agent != localSpaceAgent || p.Revoked {
				continue
			}
			if p.ID == active {
				current = true
				break
			}
			if !p.Active() {
				action = Action{Action: "$goto", Target: fedAddr("2"), Label: "Подтвердить подключение"}
				break
			}
			action = Action{
				Action: "space_profile_select", Target: p.ID, Label: "Выбрать", Style: "primary",
				Confirm:   "Открыть данные сервера «" + d.Name + "»? Существующие данные и настройки этого Mac останутся на месте.",
				ConfirmOK: "Передать управление",
			}
			break
		}
		if current {
			continue
		}
		if action.Action == "" {
			action = Action{
				Action: "space_pair_device", Target: d.Address, Label: "Подключить",
				Confirm: "Отправить запрос на подключение к «" + d.Name + "»? Подтвердите его в меню агента.", ConfirmOK: "Отправить запрос",
			}
		}
		doc.Components = append(doc.Components, Component{Type: "row", Layout: "wide", Subtitle: d.Name, Actions: []Action{action}})
	}
	s.spaceFullProfile(doc, active, selected)
	if err := s.spaceProfileMemoryCopy(doc, selected); err != nil {
		return err
	}
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: "Копии памяти папок",
		Actions: []Action{{Action: "$goto", Target: folderMemoryCopyScreen, Label: "Настроить"}}})
	doc.Components = append(doc.Components, Component{Type: "row", Subtitle: "Подключения",
		Caption: "Подключите сервер через Сёму Агента. На сервере откройте «Настройки → Система → Устройства и синхронизация» и разрешите этому Mac доступ.",
		Actions: []Action{{Action: "$goto", Target: exchangeScreen, Label: "Настроить подключение"}},
	})
	return nil
}

func (s *Server) selectSpaceProfile(req actionRequest) (string, error) {
	if req.Screen != spaceProfileScreen {
		return "", store.ErrFederation
	}
	if req.Target != "" {
		devices, err := s.discoverSpaceDevices(req.ctx)
		if err != nil {
			return "", fmt.Errorf("Сервер недоступен через агента. Проверьте подключение и повторите попытку.")
		}
		peers, err := s.eng.Federation().Peers()
		if err != nil {
			return "", err
		}
		found := false
		for _, p := range peers {
			if p.ID != req.Target || !p.Active() || p.Agent != localSpaceAgent {
				continue
			}
			for _, d := range devices {
				found = found || d.Address == p.Address
			}
		}
		if !found {
			return "", store.ErrFederation
		}
	}
	if err := s.eng.SelectProfile(req.ctx, req.Target); err != nil {
		if req.Target == "" {
			return "", err
		}
		return "", fmt.Errorf("Не удалось открыть сервер. %w", err)
	}
	return spaceProfileScreen, nil
}

func (s *Server) profileAccessSection(doc *Document) error {
	peers, err := s.eng.Federation().Peers()
	if err != nil {
		return err
	}
	areas, err := s.eng.Store().MemoryAreas()
	if err != nil {
		return err
	}
	section := Component{Type: "section", Title: "Доступ к профилю сервера"}
	for _, p := range peers {
		if !p.Active() {
			continue
		}
		action := Action{
			Action: "space_profile_allow", Target: p.ID, Label: "Разрешить",
			Confirm:   "Разрешить этому устройству открывать и изменять данные профиля сервера? Устройство получит доступ к проектам, задачам, почте, календарю, чатам и файлам через Сёму Агента.",
			ConfirmOK: "Разрешить доступ",
		}
		status := "Доступ не выдан"
		if s.eng.Federation().ProfileAccessGranted(p.ID) && !s.eng.Federation().FullProfileUIRequiresRegrant(p.ID) {
			status = "Доступ приостановлен"
			if s.eng.ProfileAccessAllowed(p.ID) {
				status = "Доступ разрешён"
			}
			action.Action, action.Label, action.Style = "space_profile_revoke", "Отозвать", "destructive"
			action.Confirm, action.ConfirmOK = "Отозвать доступ этого устройства к профилю сервера?", "Отозвать доступ"
		}
		actions := []Action{action}
		if s.eng.ProfileAccessAllowed(p.ID) {
			full := Action{Action: "space_full_profile_allow", Target: p.ID, Label: "Разрешить полное управление",
				Confirm:   "Сделать этот сервер основным хранилищем профиля для показанной пары? Данные сервера и Mac будут синхронизироваться после отдельного подтверждения на Mac.",
				ConfirmOK: "Разрешить полное управление"}
			if s.eng.Federation().FullProfileGrant(p.ID) != "" {
				full.Action, full.Label, full.Style = "space_full_profile_revoke", "Отозвать полное управление", "destructive"
				full.Confirm, full.ConfirmOK = "Остановить синхронизацию этого профиля? Уже сохранённые данные останутся в обеих копиях.", "Остановить"
			}
			if full.Action == "space_full_profile_allow" {
				mail, err := s.eng.FullProfileMailAddresses(p.ID)
				if err != nil {
					status += " · не удалось проверить переданные ящики"
				} else {
					binding := s.eng.Federation().ProfileBinding(p.ID)
					full.Target = p.ID + ":" + fullProfileConfirmation(p.ID, binding, nil, mail)
					full.Confirm += fullProfileMailConfirmation(mail)
					actions = append(actions, full)
				}
			} else {
				actions = append(actions, full)
			}
		}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: "Через " + p.Agent, Caption: status + " · " + p.Fingerprint(), Actions: actions})
		if s.eng.ProfileAccessAllowed(p.ID) {
			copyOptions, err := s.profileMemoryReceiveOptions(p.ID, p.Fingerprint())
			if err != nil {
				return err
			}
			section.Children = append(section.Children, copyOptions...)
			granted, err := s.eng.Federation().GrantedProfileCodeMemory(context.Background(), p.ID)
			if err != nil {
				return err
			}
			for _, area := range areas {
				if !store.IsProfileCodeMemoryArea(area.Name) {
					continue
				}
				caption := area.Name + " · через " + p.Agent
				item := Component{Type: "row", Subtitle: area.Title, Caption: caption}

				action := Action{Action: "space_profile_memory_allow", Target: p.ID + ":" + area.Name,
					Label: "Показывать на Mac", ConfirmOK: "Разрешить просмотр",
					Confirm: "Показывать подтверждённые записи области «" + area.Name + "» этому устройству? " + p.Fingerprint()}
				if slices.Contains(granted, area.Name) {
					action.Action, action.Label, action.ConfirmOK = "space_profile_memory_revoke", "Отозвать просмотр", "Отозвать просмотр"
					action.Confirm = "Закрыть просмотр области «" + area.Name + "» на этом Mac?"
					item.Caption += " · просмотр разрешён"

				}
				item.Actions = []Action{action}
				section.Children = append(section.Children, item)
			}
		}

	}
	if len(section.Children) == 0 {
		section.Children = []Component{{Type: "row", Subtitle: "Подтвердите подключение устройства",
			Actions: []Action{{Action: "$goto", Target: fedAddr("2"), Label: "Открыть подключения"}}}}
	}
	doc.Components = append(doc.Components, section)
	return nil
}

func (s *Server) profileAccessAction(req actionRequest) (string, error) {
	if !req.owner || req.desk || s.eng.Store().IsSourceDesk() || req.Screen != devicesScreen || req.Params["confirmed"] != "true" {
		return "", store.ErrFederation
	}
	var err error
	switch req.Action {
	case "space_profile_memory_allow", "space_profile_memory_revoke":
		peer, area, ok := strings.Cut(req.Target, ":")
		if !ok {
			return "", store.ErrFederation
		}
		err = s.eng.SetProfileCodeMemory(peer, area, req.Action == "space_profile_memory_allow")
	case "space_full_profile_allow":
		peer, approved, ok := strings.Cut(req.Target, ":")
		if !ok {
			return "", store.ErrFederation
		}
		mail, listErr := s.eng.FullProfileMailAddresses(peer)
		binding := s.eng.Federation().ProfileBinding(peer)
		if listErr != nil || binding == "" || fullProfileConfirmation(peer, binding, nil, mail) != approved {
			return "", fmt.Errorf("Состав синхронизации или подключение изменились. Откройте настройки заново.")
		}
		err = s.eng.AllowFullProfile(peer, true, mail...)
	case "space_full_profile_revoke":
		err = s.eng.AllowFullProfile(req.Target, false)
	default:
		err = s.eng.AllowProfile(req.Target, req.Action == "space_profile_allow")
	}
	if err != nil {
		return "", err
	}
	return devicesScreen, nil
}

func fullProfileConfirmation(peer, binding string, roots, mail []string) string {
	sort.Strings(roots)
	sort.Strings(mail)
	approved, _ := json.Marshal(struct {
		Peer, Binding string
		Roots, Mail   []string
	}{peer, binding, roots, mail})
	return fmt.Sprintf("%x", sha256.Sum256(approved))
}

func fullProfileMailConfirmation(mail []string) string {
	if len(mail) == 0 {
		return ""
	}
	return " В состав войдут ранее переданные ящики (" + strings.Join(mail, ", ") +
		"). При возврате Сёма проверит копию и удалит временные данные на принимающей Сёме. Письма в Gmail сохранятся."
}

func (s *Server) spaceFullProfile(doc *Document, active, selected string) {
	if selected == "" {
		return
	}
	enabled, status := s.eng.FullProfileStatus()
	workspace, originNode, _ := s.eng.Store().FullProfileOrigin()
	created := "Происхождение этого пространства ещё не закреплено"
	if workspace != "" && originNode != "" {
		created = "Создано на этом Mac · пространство " + workspace
	}
	control := "управление на этом Mac"
	if active != "" {
		control = "управление на сервере"
	}
	section := Component{Type: "section", Title: "Полное управление", Children: []Component{
		{Type: "row", Subtitle: created + " · " + control},
		{Type: "row", Subtitle: status, Caption: "Сервер хранит профиль, Mac сохраняет рабочую копию для работы без связи."},
		{Type: "row", Subtitle: "Состав синхронизации", Caption: "Почта и вложения, календари, задачи, Вики, проекты, чаты, память, файлы, настройки, переносимые секреты, граф и исходники привязанных папок."},
		{Type: "row", Subtitle: "Удостоверения устройств, системные ключи входа и локальные сборки остаются на устройстве."},
	}}
	if enabled {
		section.Children = append(section.Children, Component{Type: "button", Actions: []Action{{
			Action: "space_full_profile_disable", Label: "Остановить полную синхронизацию", Style: "destructive",
			Confirm: "Остановить передачу данных? Обе копии останутся доступны.", ConfirmOK: "Остановить",
		}}})
	}
	roots, err := s.eng.FullProfileAvailableRoots()
	if err != nil {
		section.Children = append(section.Children, Component{Type: "row", Subtitle: "Не удалось прочитать список привязанных папок", Caption: err.Error()})
	} else {
		for _, root := range roots {
			section.Children = append(section.Children, Component{Type: "row", Subtitle: root})
		}
		if active != "" {
			binding := s.eng.Federation().ProfileBinding(active)
			mail, err := s.eng.FullProfileMailAddresses(active)
			if binding != "" && err == nil {
				for _, address := range mail {
					section.Children = append(section.Children, Component{Type: "row", Subtitle: address, Caption: "Ранее переданный Gmail"})
				}
				section.Children = append(section.Children, Component{Type: "button", Actions: []Action{{
					Action:    "space_full_profile_enable",
					Target:    fullProfileConfirmation(active, binding, roots, mail),
					Label:     "Подтвердить полное управление",
					Confirm:   "Синхронизировать показанный состав с выбранным сервером? Это пространство навсегда закрепляется за этим Mac как исходный профиль. Сначала владелец сервера должен разрешить полное управление для этого подключения." + fullProfileMailConfirmation(mail),
					ConfirmOK: "Подтвердить",
				}}})
			}
		}
	}
	doc.Components = append(doc.Components, section)
}

func (s *Server) fullSpaceProfileAction(req actionRequest) (string, error) {
	if req.Screen != spaceProfileScreen {
		return "", store.ErrFederation
	}
	if req.Action == "space_full_profile_disable" {
		return spaceProfileScreen, s.eng.DisableFullProfile()
	}
	peer := s.eng.RemoteProfilePeer()
	binding := s.eng.Federation().ProfileBinding(peer)
	roots, err := s.eng.FullProfileAvailableRoots()
	if err != nil {
		return "", err
	}
	mail, err := s.eng.FullProfileMailAddresses(peer)
	if err != nil {
		return "", err
	}
	if peer == "" || binding == "" || fullProfileConfirmation(peer, binding, roots, mail) != req.Target {
		return "", fmt.Errorf("Состав синхронизации или подключение изменились. Откройте карточку профиля заново.")
	}
	return spaceProfileScreen, s.eng.EnableFullProfile(req.ctx, peer, roots, mail...)
}
