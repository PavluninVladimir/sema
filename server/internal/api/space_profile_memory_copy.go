package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	folderMemoryCopyScreen  = spaceSettingsPrefix + "memory-copies"
	profileMemorySendOn     = "space_profile_memory_send_on"
	profileMemorySendOff    = "space_profile_memory_send_off"
	profileMemoryReceiveOn  = "space_profile_memory_receive_on"
	profileMemoryReceiveOff = "space_profile_memory_receive_off"
	folderMemorySendOn      = "space_folder_memory_send_on"
	folderMemorySendOff     = "space_folder_memory_send_off"
	folderMemoryReceiveOn   = "space_folder_memory_receive_on"
	folderMemoryReceiveOff  = "space_folder_memory_receive_off"
)

func (s *Server) folderMemoryCopyOptions(doc *Document) error {
	f := s.eng.Federation()
	peers, err := f.Peers()
	if err != nil {
		return err
	}
	peers = slices.DeleteFunc(peers, func(peer store.FedPeer) bool { return f.ProfileBinding(peer.ID) == "" })
	if len(peers) == 0 {
		return nil
	}
	sends, err := f.ProfileMemorySendAreas(context.Background())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	type deviceNames struct {
		Agent   string
		Devices []spaceDevice
	}
	agents := make(map[string]bool)
	for _, peer := range peers {
		agents[peer.Agent] = true
	}
	discovered := make(chan deviceNames, len(agents))
	for agent := range agents {
		go func() {
			devices, _ := s.discoverSpaceDevicesVia(ctx, agent)
			discovered <- deviceNames{agent, devices}
		}()
	}
	configured, err := s.eng.FolderMemoryCopyOptions(ctx, peers)
	if err != nil {
		return err
	}
	names := make(map[string]map[string]string)
	for range agents {
		entry := <-discovered
		names[entry.Agent] = make(map[string]string, len(entry.Devices))
		for _, device := range entry.Devices {
			names[entry.Agent][device.Address] = device.Name
		}
	}
	section := Component{Type: "section", Title: "Копии памяти папок",
		Caption: "Сначала отметьте подключения в меню агента. На главной системе разрешите отправку для каждой области, на получателе подтвердите приём."}
	for _, peer := range peers {
		if f.ProfileBinding(peer.ID) == "" {
			continue
		}
		device := names[peer.Agent][peer.Address]
		if device == "" {
			device = peer.Agent
		}
		labelledPeer := device + " · " + peer.Fingerprint()
		options := configured[peer.ID]
		for _, grant := range sends {
			if _, _, restricted := store.ParseFolderMemoryCopyArea(grant.Area); restricted &&
				grant.Peer == peer.ID && grant.Enabled && grant.Binding == f.ProfileBinding(peer.ID) &&
				!slices.ContainsFunc(options, func(option engine.FolderMemoryCopyOption) bool { return option.Scope == grant.Area }) {
				options = append(options, engine.FolderMemoryCopyOption{Scope: grant.Area})
			}
		}
		slices.SortFunc(options, func(left, right engine.FolderMemoryCopyOption) int { return strings.Compare(left.Scope, right.Scope) })
		for _, option := range options {
			scope := option.Scope
			digest, area, _ := store.ParseFolderMemoryCopyArea(scope)
			action, label := folderMemorySendOn, "Разрешить отправку"
			confirm := "Разрешаю передачу выбранному получателю подтверждённых записей этой области для указанной папки"
			if slices.ContainsFunc(sends, func(grant store.ProfileMemorySendArea) bool {
				return grant.Peer == peer.ID && grant.Area == scope && grant.Binding == f.ProfileBinding(peer.ID) && grant.Enabled
			}) {
				action, label, confirm = folderMemorySendOff, "Отозвать отправку", "Остановить отправку и удалить копию после восстановления связи"
			}
			title := area + " · " + labelledPeer
			if option.Name != "" {
				title = option.Name + " · " + title
			}
			section.Children = append(section.Children,
				Component{Type: "row", Subtitle: title, Caption: "Код папки " + digest,
					Actions: []Action{{Action: "$copy", Target: digest, Label: "Скопировать код папки"}}},
				Component{Type: "form", Fields: []Field{{Type: "toggle", Name: "confirm_copy", Label: confirm}},
					Submit: &Action{Action: action, Target: peer.ID + ":" + scope, Label: label}})
		}
		section.Children = append(section.Children, Component{Type: "form", Title: "Принимать копию памяти папки", Caption: labelledPeer, Style: formRows,
			Fields: []Field{
				{Type: "text", Name: "folder", Label: "Код папки с главной системы"},
				{Type: "text", Name: "area", Label: "Имя области на главной системе"},
				{Type: "toggle", Name: "confirm_copy", Label: "Разрешаю приём подтверждённых записей для этой папки и области"},
			}, Submit: &Action{Action: folderMemoryReceiveOn, Target: peer.ID, Label: "Разрешить приём"}})
		scopes, err := f.ProfileMemoryReceiveScopes(context.Background(), peer.ID)
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(scopes))
		for scope := range scopes {
			keys = append(keys, scope)
		}
		slices.Sort(keys)
		for _, scope := range keys {
			digest, area, restricted := store.ParseFolderMemoryCopyArea(scope)
			if restricted {
				section.Children = append(section.Children, Component{Type: "form", Title: "Приём разрешён · " + area, Caption: labelledPeer + " · " + digest,
					Fields: []Field{{Type: "toggle", Name: "confirm_copy", Label: "Остановить приём и удалить сохранённую копию"}},
					Submit: &Action{Action: folderMemoryReceiveOff, Target: peer.ID + ":" + scope, Label: "Отозвать приём"}})
			}
		}
	}
	if len(section.Children) != 0 {
		doc.Components = append(doc.Components, section)
	}
	return nil
}

func (s *Server) spaceProfileMemoryCopy(doc *Document, peer string) error {
	if peer == "" {
		return nil
	}
	f := s.eng.Federation()
	areas, err := s.eng.Store().MemoryAreas()
	if err != nil {
		return err
	}
	selected, err := f.ProfileMemorySendAreas(context.Background())
	if err != nil {
		return err
	}
	binding := f.ProfileBinding(peer)
	section := Component{Type: "section", Title: "Копия памяти кода на сервере",
		Caption: "Сервер принимает до 50 недавних подтверждённых фактов и уроков из каждой выбранной области. Состав копии зависит от размера записей. Доступ к приёму выдаётся отдельно на сервере."}
	full, _ := s.eng.FullProfileStatus()
	for _, area := range areas {
		if area.Forget || !store.IsProfileCodeMemoryArea(area.Name) {
			continue
		}
		active := slices.ContainsFunc(selected, func(grant store.ProfileMemorySendArea) bool {
			return grant.Peer == peer && grant.Area == area.Name && grant.Binding == binding && grant.Enabled
		})
		if !active && (binding == "" || full) {
			continue
		}
		action, label := profileMemorySendOn, "Синхронизировать"
		confirm := "Разрешаю передачу серверу подтверждённых записей области «" + area.Name + "»"
		if active {
			action, label = profileMemorySendOff, "Отозвать"
			confirm = "Остановить передачу и удалить эту копию на сервере после восстановления связи"
		}
		for _, grant := range selected {
			if grant.Peer == peer && grant.Area == area.Name && grant.Binding == binding && !grant.Enabled && grant.Pending {
				confirm += ". Удаление прежней копии ожидает связи с сервером"
				break
			}
		}
		section.Children = append(section.Children, Component{Type: "form", Title: area.Title, Caption: area.Name, Style: formRows,
			Fields: []Field{{Type: "toggle", Name: "confirm_copy", Label: confirm}},
			Submit: &Action{Action: action, Target: peer + ":" + area.Name, Label: label}})
	}
	if len(section.Children) != 0 {
		doc.Components = append(doc.Components, section)
	}
	return nil
}

func (s *Server) profileMemoryReceiveOptions(peer, fingerprint string) ([]Component, error) {
	scopes, err := s.eng.Federation().ProfileMemoryReceiveScopes(context.Background(), peer)
	if err != nil {
		return nil, err
	}
	out := []Component{{Type: "form", Title: "Принимать копию памяти кода", Caption: fingerprint, Style: formRows,
		Fields: []Field{
			{Type: "text", Name: "area", Label: "Имя области на Mac"},
			{Type: "toggle", Name: "confirm_copy", Label: "Разрешаю этому Mac передавать подтверждённые записи указанной области"},
		},
		Submit: &Action{Action: profileMemoryReceiveOn, Target: peer, Label: "Разрешить приём"},
	}}
	names := make([]string, 0, len(scopes))
	for area := range scopes {
		if store.IsProfileCodeMemoryArea(area) {
			names = append(names, area)
		}
	}
	slices.Sort(names)
	for _, area := range names {
		out = append(out, Component{Type: "form", Title: "Приём разрешён · " + area, Caption: fingerprint, Style: formRows,
			Fields: []Field{{Type: "toggle", Name: "confirm_copy", Label: "Остановить приём и удалить копию этой области"}},
			Submit: &Action{Action: profileMemoryReceiveOff, Target: peer + ":" + area, Label: "Отозвать"}})
	}
	return out, nil
}

func (s *Server) profileMemoryCopyAction(req actionRequest) (string, error) {
	if !req.owner || req.Params["confirm_copy"] != "true" {
		return "", fmt.Errorf("Подтвердите изменение доступа к копии памяти кода")
	}
	switch req.Action {
	case folderMemorySendOn, folderMemorySendOff, folderMemoryReceiveOn, folderMemoryReceiveOff:
		if req.Screen != folderMemoryCopyScreen || req.ctx == nil {
			return "", store.ErrFederation
		}
		if req.Action == folderMemoryReceiveOn {
			scope := store.FolderMemoryCopyArea(strings.TrimSpace(req.Params["folder"]), strings.TrimSpace(req.Params["area"]))
			if scope == "" {
				return "", store.ErrFederation
			}
			return folderMemoryCopyScreen, s.eng.SetProfileMemoryReceive(req.Target, scope, true)
		}
		peer, scope, ok := strings.Cut(req.Target, ":")
		if !ok {
			return "", store.ErrFederation
		}
		if _, _, restricted := store.ParseFolderMemoryCopyArea(scope); !restricted {
			return "", store.ErrFederation
		}
		if req.Action == folderMemoryReceiveOff {
			return folderMemoryCopyScreen, s.eng.SetProfileMemoryReceive(peer, scope, false)
		}
		return folderMemoryCopyScreen, s.eng.SetProfileMemorySend(peer, scope, req.Action == folderMemorySendOn)
	case profileMemorySendOn, profileMemorySendOff:
		if !req.desk || req.Screen != spaceProfileScreen {
			return "", store.ErrFederation
		}
		peer, area, ok := strings.Cut(req.Target, ":")
		if !ok {
			return "", store.ErrFederation
		}
		if !store.IsProfileCodeMemoryArea(area) {
			return "", store.ErrFederation
		}
		return spaceProfileScreen, s.eng.SetProfileMemorySend(peer, area, req.Action == profileMemorySendOn)
	case profileMemoryReceiveOn, profileMemoryReceiveOff:
		if req.desk || req.Screen != devicesScreen {
			return "", store.ErrFederation
		}
		peer, area := req.Target, strings.TrimSpace(req.Params["area"])
		if req.Action == profileMemoryReceiveOff {
			var ok bool
			peer, area, ok = strings.Cut(req.Target, ":")
			if !ok {
				return "", store.ErrFederation
			}
		}
		if !store.IsProfileCodeMemoryArea(area) {
			return "", store.ErrFederation
		}
		return devicesScreen, s.eng.SetProfileMemoryReceive(peer, area, req.Action == profileMemoryReceiveOn)
	}
	return "", errUnhandled
}
