package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const profileMailActionPrefix = "profile_mail_"

type profileMailReviewAccount struct {
	ID, Email, Executor, Mode string
	Fields                    []string
}

func profileMailLink(info engine.MailControlInfo, account string) (engine.MailControlLink, bool) {
	for _, link := range info.Links {
		if link.Account == account && !link.Grant {
			return link, true
		}
	}
	return engine.MailControlLink{}, false
}

func (s *Server) profileMailReview(info engine.MailControlInfo, accountID string) ([]profileMailReviewAccount, error) {
	var review []profileMailReviewAccount
	for _, account := range s.eng.Accounts() {
		if accountID != "" && account.Name != accountID {
			continue
		}
		if _, linked := profileMailLink(info, account.Name); linked {
			continue
		}
		route, err := s.eng.Store().SourceRoute("mail", account.Name)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(route.Executor, "agent:") {
			continue
		}
		review = append(review, profileMailReviewAccount{
			ID: account.Name, Email: account.Username, Executor: route.Executor, Mode: route.Mode, Fields: route.Fields,
		})
	}
	slices.SortFunc(review, func(a, b profileMailReviewAccount) int { return strings.Compare(a.ID, b.ID) })
	return review, nil
}

func profileMailFields(mode string) []string {
	switch mode {
	case "headers":
		return []string{"headers"}
	case "body":
		return []string{"headers", "body"}
	default:
		return nil
	}
}

func profileMailFieldLabel(fields []string) string {
	if slices.Contains(fields, "body") {
		return "Заголовки и текст писем"
	}
	return "Только заголовки писем"
}

func profileMailReviewKey(peer, account, mode string, review []profileMailReviewAccount) string {
	raw, _ := json.Marshal([]any{peer, account, mode, review})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func profileMailPeerLabel(peers []store.ModelPeer, peer store.ModelPeer) string {
	for _, another := range peers {
		if another.ID != peer.ID && another.Name == peer.Name {
			return peer.Name + " · " + clipRunes(peer.ID, 8)
		}
	}
	return peer.Name
}

func profileMailTransferRows(peers []store.ModelPeer, account string, review []profileMailReviewAccount) []Component {
	if len(review) == 0 {
		return nil
	}
	emails := make([]string, 0, len(review))
	for _, a := range review {
		label := a.Email
		if label == "" {
			label = a.ID
		}
		emails = append(emails, label)
	}
	title := "Передать почту профиля серверу"
	if account != "" {
		title = "Передать этот ящик серверу"
	}
	var rows []Component
	for _, peer := range peers {
		if !peer.Online {
			continue
		}
		label := profileMailPeerLabel(peers, peer)
		choice := Action{Label: title, Style: "primary"}
		for _, mode := range []string{"headers", "body"} {
			fields := profileMailFieldLabel(profileMailFields(mode))
			choice.Options = append(choice.Options, Action{
				Action: profileMailActionPrefix + "transfer_" + mode,
				Target: peer.ID + "/" + profileMailReviewKey(peer.ID, account, mode, review) + "/" + account,
				Label:  fields, ConfirmOK: "Передать",
				Confirm: fmt.Sprintf("Передать загрузку серверу «%s» для %s? На компьютер будут копироваться %s.", label, strings.Join(emails, ", "), strings.ToLower(fields)),
			})
		}
		rows = append(rows, Component{
			Type: "row", Subtitle: label, Caption: strings.Join(emails, ", "), Actions: []Action{choice},
		})
	}
	return rows
}

func profileMailBulk(info engine.MailControlInfo, review []profileMailReviewAccount) Component {
	section := Component{Type: "section", ID: "profile-mail", Title: "Почта профиля на сервере"}
	section.Children = []Component{{Type: "text", Text: "Подключите почтовый ящик, например Gmail, на сервере Сёмы, а затем добавьте этот же ящик на компьютере. После успешного входа на сервере разрешите этому компьютеру копировать заголовки либо заголовки и текст. Подтвердите связь компьютера и сервера через общего агента."}}
	rows := profileMailTransferRows(info.Peers, "", review)
	if len(info.Peers) == 0 {
		section.Children = append(section.Children, Component{Type: "row", Subtitle: "Подключить сервер через агента",
			Actions: []Action{{Action: "$goto", Target: fedAddr("1"), Label: "Открыть «Другие Сёмы»", Style: "primary"}}})
	} else if len(review) == 0 {
		section.Children = append(section.Children, Component{Type: "text", Text: "Нет ящиков для передачи. Ящики, закреплённые за агентами, остаются на своих устройствах."})
	} else if len(rows) == 0 {
		section.Children = append(section.Children, Component{Type: "row", Subtitle: "Агент сейчас не на связи",
			Actions: []Action{{Action: "$goto", Target: fedAddr("1"), Label: "Проверить «Другие Сёмы»", Style: "primary"}}})
	}
	section.Children = append(section.Children, rows...)
	return section
}

func (s *Server) profileMailAccount(info engine.MailControlInfo, link engine.MailControlLink, linked bool, account string, review []profileMailReviewAccount) []Component {
	var rows []Component
	if linked {
		row := Component{Type: "row", Subtitle: "Почту загружает сервер Сёмы", Caption: profileMailFieldLabel(link.Fields), Meta: link.LastSync}
		if link.Notice != "" {
			row.Caption += ". " + link.Notice
		}
		row.Actions = []Action{
			{Action: profileMailActionPrefix + "sync", Target: link.Peer + "/" + account, Label: "Синхронизировать"},
			{Action: profileMailActionPrefix + "return", Target: link.Peer + "/" + account, Label: "Вернуть загрузку", Style: "primary",
				Confirm: "Восстановить прежний маршрут почты на компьютере? Почтовый ящик на сервере продолжит работать со своими настройками.", ConfirmOK: "Вернуть загрузку"},
		}
		return []Component{row}
	}
	if info.Desk {
		return profileMailTransferRows(info.Peers, account, review)
	}
	for _, grant := range info.Links {
		if grant.Account != account || !grant.Grant {
			continue
		}
		name := grant.Peer
		for _, peer := range info.Peers {
			if peer.ID == grant.Peer {
				name = profileMailPeerLabel(info.Peers, peer)
				break
			}
		}
		rows = append(rows, Component{Type: "row", Subtitle: "Разрешение для «" + name + "»", Caption: profileMailFieldLabel(grant.Fields),
			Actions: []Action{{Action: profileMailActionPrefix + "revoke", Target: grant.Peer + "/" + account, Label: "Отозвать разрешение", Confirm: "Прекратить отправку копий на этот компьютер?", ConfirmOK: "Отозвать"}},
		})
	}
	if len(info.Peers) == 0 {
		return rows
	}
	if s.eng.MailConf(account).Connected == "" {
		return append(rows, Component{Type: "text", Text: "Разрешение можно выдать после успешной загрузки этого ящика на сервере."})
	}
	peers, labels := []string{""}, []string{"Выберите компьютер"}
	for _, peer := range info.Peers {
		if peer.Online {
			peers, labels = append(peers, peer.ID), append(labels, profileMailPeerLabel(info.Peers, peer))
		}
	}
	if len(peers) == 1 {
		return append(rows, Component{Type: "text", Text: "Дождитесь подключения компьютера через агента, чтобы выдать разрешение."})
	}
	rows = append(rows, Component{
		Type: "form", ID: "profile-mail-grant-" + account, Style: formRows, Title: "Разрешить копирование на компьютер",
		Fields: []Field{
			{Type: "picker", Name: "peer", Label: "Компьютер", Options: peers, OptionLabels: labels},
			{Type: "picker", Name: "fields", Label: "Что копировать", Options: []string{"", "headers", "body"},
				OptionLabels: []string{"Выберите состав копии", "Только заголовки писем", "Заголовки и текст писем"}},
		},
		Submit: &Action{Action: profileMailActionPrefix + "grant", Target: account, Label: "Разрешить", Confirm: "Разрешить выбранному компьютеру получать выбранные поля этого ящика?", ConfirmOK: "Разрешить"},
	})
	return rows
}

func (s *Server) profileMailAction(req actionRequest, op string) (string, error) {
	if !req.owner || req.ctx == nil || req.Screen != devicesScreen && !(req.desk && (req.Screen == spaceMail || req.Screen == spacePending) && (op == "return" || op == "sync" || op == "transfer_body" || op == "transfer_headers")) {
		return "", store.ErrFederation
	}
	s.sourceRouteMu.Lock()
	defer s.sourceRouteMu.Unlock()
	info := s.eng.MailControl()
	var account, peer string
	var fields []string
	switch op {
	case "transfer_headers", "transfer_body":
		peerID, selection, ok := strings.Cut(req.Target, "/")
		key, scope, hasScope := strings.Cut(selection, "/")
		if !req.desk || !info.Desk || !ok || !hasScope || !slices.ContainsFunc(info.Peers, func(p store.ModelPeer) bool { return p.ID == peerID && p.Online }) {
			return "", store.ErrFederation
		}
		mode := strings.TrimPrefix(op, "transfer_")
		review, err := s.profileMailReview(info, scope)
		if err != nil {
			return "", err
		}
		if len(review) == 0 || profileMailReviewKey(peerID, scope, mode, review) != key {
			return "", fmt.Errorf("список ящиков изменился, откройте настройки и подтвердите передачу снова")
		}
		reviewed := make(map[string]string, len(review))
		for _, a := range review {
			reviewed[a.ID] = a.Email
		}
		return req.Screen, s.eng.TransferReviewedMail(req.ctx, peerID, scope, profileMailFields(mode), reviewed)
	case "grant":
		peer, account, fields = req.Params["peer"], req.Target, profileMailFields(req.Params["fields"])
		if info.Desk || req.desk || peer == "" || account == "" || len(fields) == 0 {
			return "", store.ErrFederation
		}
	case "sync", "return", "revoke":
		peer, account, _ = strings.Cut(req.Target, "/")
		if peer == "" || account == "" || (op == "revoke" && (info.Desk || req.desk)) || (op != "revoke" && (!info.Desk || !req.desk)) {
			return "", store.ErrFederation
		}
	default:
		return "", errUnhandled
	}
	return req.Screen, s.eng.ChangeMailControl(req.ctx, op, peer, account, fields)
}
