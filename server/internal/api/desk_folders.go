package api

import (
	"errors"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func deskReadProblem(err error) string {
	switch {
	case errors.Is(err, ews.ErrLoginRefused):
		return "Exchange отклонил вход. Проверьте подключение в настройках ящика."
	case errors.Is(err, ews.ErrForbidden), ews.IsCode(err, "ErrorAccessDenied"):
		return "Exchange не разрешил чтение. Проверьте права доступа."
	default:
		return "Не удалось обновить данные. Проверьте сеть или VPN и повторите попытку."
	}
}

const deskFoldersPage = mailClientScreen + "folders"

func (s *Server) readDeskFolders(account string) ([]string, string) {
	boxes, err := s.eng.ClientMailboxes(account)
	if err != nil {
		return nil, deskReadProblem(err)
	}
	var names []string
	for _, b := range boxes {
		if b.Selectable() && b.Name != "" {
			names = append(names, b.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), ""
}

// При входе показываем папки, полученные при последней успешной проверке
// ящика. В фоне читаем актуальный список, независимо от настроек разбора.
func (s *Server) deskFolderMenu(doc *Document, screen string) {
	overview := screen == deskFoldersPage
	if overview {
		doc.Active, doc.ActiveTab, doc.Heading, doc.Layout = "inbox", deskFoldersPage, "Папки", "read"
		doc.ToolbarActions = []Action{{Action: "desk_refresh_folders", Label: "Обновить папки"}}
	}
	var boxes []Screen
	for _, scr := range doc.Screens {
		if scr.ID == "inbox" {
			boxes = scr.Children
			break
		}
	}
	for i, sc := range boxes {
		name, ok := strings.CutPrefix(sc.ID, "inbox@")
		if !ok || name == "" {
			continue
		}
		conf := s.eng.MailConf(name)
		var load func() ([]string, string)
		if overview || ((screen == "inbox" || screen == sc.ID) && (conf.Auth == store.AuthEWS || conf.Connected != "")) {
			load = func() ([]string, string) { return s.readDeskFolders(name) }
		}
		result := s.deskData.folders.get(sourceKey(name, conf), load)
		names := result.items
		if result.loaded.IsZero() && conf.Connected != "" {
			names = conf.Folders
		}
		section := Component{Type: "section", Title: name}
		if overview {
			status := result.problem
			if result.loading {
				status = "Обновляем папки…"
			}
			if status != "" && len(names) > 0 {
				status += " Показан предыдущий список."
			}
			if status == "" && len(names) == 0 {
				status = "Нет доступных папок."
			}
			if status != "" {
				section.Children = append(section.Children, Component{Type: "text", Text: status})
			}
		}
		for _, folder := range names {
			if folder == "" || strings.ContainsAny(folder, "\x00\r\n") {
				continue
			}
			label := folder
			if strings.EqualFold(folder, "INBOX") {
				label = "Входящие"
			}
			pos := engine.MailPosition{Account: name, Folder: folder}
			target := mailClientScreen + "folder~" + clientPosition(pos)
			boxes[i].Children = append(boxes[i].Children, Screen{ID: target, Title: label, Icon: "folder"})
			if overview {
				section.Children = append(section.Children, Component{Type: "row", Subtitle: label, Actions: []Action{calendarLink(target, "Открыть")}})
			}
		}
		if overview {
			doc.Components = append(doc.Components, section)
		}
	}
	if overview && len(doc.Components) == 0 {
		doc.Components = []Component{emptyState("Нет ящиков", "Подключите почту в настройках.", "envelope")}
	}
}

func deskFolderTarget(doc *Document, screen string) {
	if !strings.HasPrefix(screen, mailClientScreen+"folder~") {
		return
	}
	doc.ActiveTab = screen
	if len(doc.Components) > 0 && doc.Components[0].Type == "crumb" {
		doc.Components[0] = backCrumb(deskFoldersPage, "Папки", doc.Heading)
	}
}

func deskFolderFailure(doc *Document, page, title string, err error) {
	detail := deskReadProblem(err)
	// IMAP-переходник возвращает коды EWS в тексте статуса.
	switch {
	case strings.Contains(err.Error(), "ErrorInvalidRequest"):
		detail = "Exchange отклонил запрос. Повторите попытку или выберите другую папку."
	case strings.Contains(err.Error(), "ErrorAccessDenied"):
		detail = "Нет доступа к этой папке. Проверьте права в почтовом ящике."
	}
	retry := mailClientLink(page, "Повторить")
	retry.Style = "primary"
	doc.Components = append(doc.Components, Component{Type: "row", Level: LevelWarn, Title: title, Caption: detail, Actions: []Action{retry}})
}
