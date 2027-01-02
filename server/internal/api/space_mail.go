package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const spaceMail = spaceSettingsPrefix + "mail"
const spacePending = spaceSettingsPrefix + "mail-pending"

func (s *Server) spaceMailPage(doc *Document, pending bool) error {
	if !doc.modelControlLive || !doc.deskLive || doc.guest || doc.offline {
		return store.ErrFederation
	}
	doc.Heading = "Получение почты"
	doc.Subheading = "Где Сёма проверяет почту? Письма остаются доступны в этом приложении."
	doc.ToolbarActions = []Action{{Action: "$goto", Target: devicesScreen, Label: "Дополнительно"}}
	info := s.eng.MailControl()
	if !info.Desk {
		return store.ErrFederation
	}
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	if pending {
		add(Component{Type: "text", Text: "На сервере откройте «Настройки → Система → Устройства и синхронизация» и разрешите приём ящика. Затем нажмите «Завершить передачу» здесь. Повторно вводить пароль не нужно."})
	}
	review, err := s.profileMailReview(info, "")
	if err != nil {
		return err
	}
	devices, _ := s.discoverSpaceDevices(context.Background())
	peers, _ := s.eng.Federation().Peers()
	for i, p := range info.Peers {
		for _, n := range peers {
			if n.ID == p.ID {
				for _, d := range devices {
					if d.Address == n.Address {
						info.Peers[i].Name = d.Name
					}
				}
			}
		}
	}
	for _, a := range s.eng.Accounts() {
		section := Component{Type: "section", Title: a.Username}
		if l, ok := profileMailLink(info, a.Name); ok {
			section.Children = s.profileMailAccount(info, l, true, a.Name, nil)
			add(section)
			continue
		}
		for _, r := range review {
			if r.ID != a.Name {
				continue
			}
			for _, p := range info.Peers {
				if !p.Online {
					continue
				}
				name := profileMailPeerLabel(info.Peers, p)
				if name == localSpaceAgent {
					name = "Сервер · " + clipRunes(p.ID, 8)
				}
				if a.IMAPHost != "imap.gmail.com" || a.Auth != "password" {
					section.Children = append(section.Children, profileMailTransferRows([]store.ModelPeer{p}, a.Name, []profileMailReviewAccount{r})...)
					continue
				}
				label := "Передать управление"
				if pending {
					label = "Завершить передачу"
				}
				key := profileMailReviewKey(p.ID, a.Name, "gmail", []profileMailReviewAccount{r})
				action := Action{Action: "profile_mail_gmail", Target: p.ID + "/" + key + "/" + a.Name, Label: label, Style: "primary", ConfirmOK: label, Confirm: fmt.Sprintf("Передать %s на %s? После разрешения сервер получит логин, пароль приложения и настройки получения через агента. Сервер будет проверять Gmail, а Mac — получать заголовки и текст писем.", a.Username, name)}
				section.Children = append(section.Children, Component{Type: "row", Layout: "wide", Subtitle: "Сейчас — на этом Mac", Caption: "На сервере " + name + " почта будет обновляться и при выключенном Mac.", Actions: []Action{action}})
			}
			if len(section.Children) == 0 {
				section.Children = []Component{{Type: "row", Subtitle: "На этом Mac", Caption: "Подключите сервер через агента и подтвердите связь.", Actions: []Action{{Action: "$goto", Target: spaceSettingsPrefix + "devices", Label: "Устройства"}}}}
			}
		}
		if len(section.Children) == 0 {
			section.Children = []Component{{Type: "text", Text: "Ящик закреплён за другим устройством. Откройте «Дополнительно»."}}
		}
		add(section)
	}
	if len(doc.Components) == 0 {
		add(Component{Type: "text", Text: "В этом пространстве ещё нет почтовых ящиков."})
	}
	return nil
}

func (s *Server) gmailAction(req actionRequest) (string, error) {
	if !req.owner || req.ctx == nil {
		return "", store.ErrFederation
	}
	if req.Action == "profile_mail_accept" || req.Action == "profile_mail_decline" {
		if req.desk || req.Screen != devicesScreen {
			return "", store.ErrFederation
		}
		return devicesScreen, s.eng.DecideGmail(req.Target, req.Action == "profile_mail_accept")
	}
	if !req.desk || (req.Screen != spaceMail && req.Screen != spacePending) || req.Params["confirmed"] != "true" {
		return "", store.ErrFederation
	}
	peer, t, _ := strings.Cut(req.Target, "/")
	key, account, ok := strings.Cut(t, "/")
	if !ok || account == "" || peer == "" {
		return "", store.ErrFederation
	}
	s.sourceRouteMu.Lock()
	defer s.sourceRouteMu.Unlock()
	review, err := s.profileMailReview(s.eng.MailControl(), account)
	if err != nil || len(review) != 1 || key != profileMailReviewKey(peer, account, "gmail", review) {
		return "", store.ErrFederation
	}
	err = s.eng.TransferGmail(req.ctx, peer, account, review[0].Email)
	if err == engine.ErrGmailPending {
		return spacePending, nil
	}
	return spaceMail, err
}

func (s *Server) gmailRequests(doc *Document) {
	for _, o := range s.eng.GmailOffers() {
		note := "Разрешить приём настроек Gmail и пароля приложения от устройства " + clipRunes(o.Peer, 8) + "? Оно будет получать заголовки и текст писем."
		row := Component{Type: "row", Subtitle: o.Email, Caption: note}
		if o.Approved {
			row.Caption = "Разрешено один раз. Завершите передачу в приложении на Mac."
		} else {
			row.Actions = []Action{{Action: "profile_mail_accept", Target: o.ID, Label: "Разрешить один раз", Style: "primary", Confirm: note + " Ящик " + o.Email + ".", ConfirmOK: "Разрешить"}}
		}
		row.Actions = append(row.Actions, Action{Action: "profile_mail_decline", Target: o.ID, Label: "Отклонить"})
		doc.Components = append(doc.Components, Component{Type: "section", Title: "Получение почты на сервере", Children: []Component{row}})
	}
}
