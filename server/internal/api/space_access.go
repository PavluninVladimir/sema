package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const localSpaceAgent = "Mac-Desktop"

func (s *Server) spaceResetPreview(doc *Document) error {
	agents, err := s.spaceAgents(s.agentLinksFor(doc))
	if err != nil {
		return err
	}
	doc.Heading = "Отозвать все права?"
	doc.Subheading = "Только для текущего пространства. Другие пространства и их настройки не изменятся."
	var rows []Component
	for _, a := range agents {
		name := a.Name
		if name == localSpaceAgent {
			name = "Этот Mac"
		}
		rows = append(rows, Component{Type: "row", Subtitle: name, Caption: fmt.Sprintf("Разрешено %d из %d · останется 0", a.Allowed, a.Total)})
	}
	rows = append(rows, Component{Type: "row", Subtitle: "Обмен и синхронизация остановятся", Caption: "Агенты потеряют доступ к данным, памяти и поручениям этого пространства. Для повторного доступа потребуется заново выдать права."},
		Component{Type: "row", Subtitle: "Данные сохранятся", Caption: "Задачи, документы и файлы останутся на месте. Уже полученные другими устройствами копии не удалятся."})
	doc.Components = []Component{{Type: "section", Title: "Что изменится", Children: rows}, {Type: "button", Actions: []Action{
		{Action: "space_reset_permissions", Target: "current-space", Label: "Отозвать все права", Style: "destructive", Confirm: "Остановить обмен и отозвать все права агентов в этом пространстве? Чтобы вернуть доступ, придётся выдать разрешения заново.", ConfirmOK: "Отозвать все права"},
		{Action: "$goto", Target: spaceSettingsPrefix + "rights", Label: "Отмена"},
	}}}
	doc.ToolbarActions = nil
	return nil
}

type spaceDevice struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

func (s *Server) discoverSpaceDevices(parent context.Context) ([]spaceDevice, error) {
	return s.discoverSpaceDevicesVia(parent, localSpaceAgent)
}

func (s *Server) discoverSpaceDevicesVia(parent context.Context, agent string) ([]spaceDevice, error) {
	if !s.eng.FederationOn() || !s.eng.AgentAllowed(agent, "обмен") {
		return nil, store.ErrFederation
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	raw, err := s.eng.AskAgent(ctx, agent, "обмен", "обмен.устройства", struct{}{})
	var reply struct {
		Devices []spaceDevice `json:"devices"`
	}
	if err != nil || len(raw) > 32768 || store.Strict(raw, &reply, 6) != nil {
		return nil, store.ErrFederation
	}
	me, err := s.eng.Federation().Identity()
	if err != nil {
		return nil, err
	}
	var devices []spaceDevice
	for _, d := range reply.Devices {
		if _, err := hex.DecodeString(d.Address); err != nil || len(d.Address) != 64 || d.Address == me.Address || len(d.Name) > 255 || strings.TrimSpace(d.Name) == "" || strings.ContainsAny(d.Name, "\r\n\t") {
			continue
		}
		devices = append(devices, d)
	}
	return devices, nil
}
func (s *Server) spaceDevices(doc *Document) error {
	doc.Heading = "Подключить другую Сёму"
	doc.Subheading = "Выберите устройство и подтвердите запрос в меню агента у часов. Доступ к данным настраивается отдельно."
	devices, err := s.discoverSpaceDevices(context.Background())
	f := s.eng.Federation()
	peers, e := f.Peers()
	if e != nil {
		return e
	}
	var rows []Component
	for _, d := range devices {
		r := Component{Type: "row", Layout: "wide", Subtitle: d.Name, Caption: "На связи через агент этого Mac", Actions: []Action{{Action: "space_pair_device", Target: d.Address, Label: "Подключить", Style: "primary", Confirm: "Отправить запрос на подключение к «" + d.Name + "»? Затем подтвердите его в меню агента. Синхронизация данных останется выключенной.", ConfirmOK: "Отправить запрос"}}}
		for _, p := range peers {
			if p.Address != d.Address || p.Revoked {
				continue
			}
			r.Caption = "Ожидает подтверждения на обоих устройствах"
			r.Actions = []Action{{Action: "$goto", Target: fedAddr("2"), Label: "Сверить отпечатки"}}
			if p.Active() {
				r.Caption = "Подключено"
				r.Actions = []Action{{Action: "$goto", Target: spaceSettingsPrefix + "modes", Label: "Управление"}}
			}
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		note := "Проверьте, что агент подключён к обеим Сёмам и на сервере разрешён обмен."
		if err != nil {
			note = "Не удалось получить список. Проверьте подключение и версию агента или используйте код."
		}
		rows = append(rows, Component{Type: "row", Subtitle: "Других устройств не видно", Caption: note})
	}
	doc.Components = []Component{{Type: "section", Title: "Доступные устройства", Children: rows},
		{Type: "row", Subtitle: "Подключить по коду", Caption: "Если устройство не появилось в списке или сервер работает на предыдущей версии.", Actions: []Action{{Action: "$goto", Target: fedAddr("3"), Label: "По коду"}}},
		{Type: "row", Subtitle: "Уже отправили запрос?", Actions: []Action{{Action: "$goto", Target: fedAddr("2"), Label: "Проверить связь"}}}}
	return nil
}
func (s *Server) spaceOwnerAction(req actionRequest) (string, error) {
	if !req.desk || !req.owner || req.ctx == nil || req.Params["confirmed"] != "true" {
		return "", store.ErrFederation
	}
	if req.Action == "space_full_profile_enable" || req.Action == "space_full_profile_disable" {
		return s.fullSpaceProfileAction(req)
	}
	if req.Action == "space_profile_select" {
		return s.selectSpaceProfile(req)
	}
	if req.Action == "space_reset_permissions" {
		if req.Screen != spaceSettingsPrefix+"reset" || req.Target != "current-space" {
			return "", store.ErrFederation
		}
		if err := s.eng.ResetSpacePermissions(); err != nil {
			return "", err
		}
		s.mu.Lock()
		s.fedInvite = nil
		s.freshInvite = nil
		s.mu.Unlock()
		return spaceSettingsPrefix + "reset-done", nil
	}
	if req.Action != "space_pair_device" || (req.Screen != spaceSettingsPrefix+"devices" && req.Screen != spaceProfileScreen) {
		return "", store.ErrFederation
	}
	ctx, cancel := context.WithTimeout(req.ctx, 75*time.Second)
	defer cancel()
	devices, err := s.discoverSpaceDevices(ctx)
	if err != nil {
		return "", err
	}
	for _, d := range devices {
		if d.Address == req.Target {
			return s.inviteSpaceDevice(ctx, d)
		}
	}
	return "", fmt.Errorf("Устройство больше не на связи. Обновите список.")
}

func (s *Server) inviteSpaceDevice(ctx context.Context, d spaceDevice) (string, error) {
	f := s.eng.Federation()
	v := f.View()
	for _, p := range v.Peers {
		if p.Address == d.Address && !p.Revoked {
			return fedAddr("2"), nil
		}
	}
	// Не включаем устройство в чужую группу автоматически.
	const name = "Устройства пространства"
	group := ""
	for _, g := range v.Groups {
		if g.Title == name {
			group = g.ID
			break
		}
	}
	if group == "" && len(v.Groups) == 1 && len(v.Peers) == 0 && v.Groups[0].Title == "Личное" {
		group = v.Groups[0].ID
	}
	if group == "" {
		var err error
		group, err = f.NewGroup(name)
		if err != nil {
			return "", err
		}
	}
	code, err := f.Invite(localSpaceAgent, group, time.Minute)
	if err != nil {
		return "", err
	}
	// Неиспользованное приглашение гасится и при отказе, и при тайм-ауте.
	defer func() {
		raw, _ := base64.RawURLEncoding.DecodeString(code)
		var v store.FedInvite
		if store.Strict(raw, &v, 8) == nil {
			token, _ := hex.DecodeString(v.Token)
			digest := sha256.Sum256(token)
			_ = f.RevokeInvite(hex.EncodeToString(digest[:]))
		}
	}()
	raw, err := s.eng.AskAgent(ctx, localSpaceAgent, "обмен", "обмен.пригласить", map[string]string{"address": d.Address, "code": code})
	var reply struct {
		Joined bool   `json:"joined"`
		ID     string `json:"id"`
	}
	if err == nil && store.Strict(raw, &reply, 4) == nil && reply.Joined {
		peers, _ := f.Peers()
		for _, p := range peers {
			if p.ID == reply.ID && p.Address == d.Address && p.Agent == localSpaceAgent && !p.Revoked {
				return fedAddr("2"), nil
			}
		}
	}
	return "", spaceInviteFailure(err)
}

func spaceInviteFailure(err error) error {
	if err == nil {
		return fmt.Errorf("Не удалось сверить ответ устройства. Откройте «К обмену» и проверьте список подключений.")
	}
	switch err.Error() {
	case "агент не получил подтверждение подключения":
		return fmt.Errorf("Агент не получил подтверждение. Нажмите «Подключить» ещё раз и разрешите подключение в меню у часов.")
	case "space_pair_unsupported":
		return fmt.Errorf("На выбранном устройстве старая версия Сёмы. Обновите её или выберите «Подключить по коду» ниже.")
	case "space_pair_timeout", context.DeadlineExceeded.Error():
		return fmt.Errorf("Время ожидания истекло. Проверьте список подключений перед повторной попыткой.")
	case "вторая Сёма не приняла приглашение. Проверьте версию и разрешение обмена":
		return fmt.Errorf("На Mac запрос подтверждён. Другая Сёма не приняла приглашение. Проверьте, включён ли там обмен и разрешён ли он агенту. Для старой версии выберите «Подключить по коду» ниже.")
	case "устройство недоступно через агента":
		return fmt.Errorf("Устройство отключилось или приглашение истекло. Обновите список и повторите подключение.")
	}
	return fmt.Errorf("Не удалось получить ответ от агента. Проверьте его подключение в профиле.")
}
