package api

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func deskReadProblem(err error) string {
	switch {
	case errors.Is(err, engine.ErrSourceAssignedElsewhere):
		return "Почту загружает другое устройство. Здесь доступны локальные копии."
	case errors.Is(err, ews.ErrLoginRefused):
		return "Exchange отклонил вход. Проверьте подключение в настройках ящика."
	case errors.Is(err, ews.ErrForbidden), ews.IsCode(err, "ErrorAccessDenied"):
		return "Exchange не разрешил чтение. Проверьте права доступа."
	default:
		return "Не удалось обновить данные. Проверьте сеть или VPN и повторите попытку."
	}
}

const deskFoldersPage = mailClientScreen + "folders"

type deskFolder struct {
	name, icon, title, badge string
	rank                     int
	directory                *ews.PreviewFolders
}

func folderLabel(name string, attrs []imap.MailboxAttr) deskFolder {
	f := deskFolder{name: name, title: name, icon: "folder", rank: 10}
	switch {
	case strings.EqualFold(name, "INBOX"):
		f.title, f.icon, f.rank = "Входящие", "inbox", 0
	case slices.Contains(attrs, imap.MailboxAttrArchive):
		f.icon, f.rank = "archive", 1
	case slices.Contains(attrs, imap.MailboxAttrDrafts):
		f.icon, f.rank = "file-pen", 2
	case slices.Contains(attrs, imap.MailboxAttrSent):
		f.icon, f.rank = "send", 3
	case slices.Contains(attrs, imap.MailboxAttrTrash):
		f.icon, f.rank = "trash", 5
	case slices.Contains(attrs, imap.MailboxAttrJunk):
		f.icon, f.rank = "ban", 6
	default:
		switch strings.ToLower(name) {
		case "archive", "архив":
			f.icon, f.rank = "archive", 1
		case "drafts", "черновики":
			f.icon, f.rank = "file-pen", 2
		case "sent", "sent items", "отправленные":
			f.icon, f.rank = "send", 3
		case "запланированные", "отложено", "отложенные", "snoozed", "scheduled":
			f.icon, f.rank = "clock", 4
		case "trash", "deleted items", "удаленные", "удалённые", "корзина":
			f.icon, f.rank = "trash", 5
		case "спам", "нежелательная почта", "spam", "junk", "junk email":
			f.icon, f.rank = "ban", 6
		case "rss-каналы", "rss feeds", "rss subscriptions":
			f.icon = "rss"
		case "журнал бесед", "conversation history":
			f.icon = "message-square"
		}
	}
	if strings.HasPrefix(name, "INBOX/") {
		f.title = "Входящие/" + strings.TrimPrefix(name, "INBOX/")
	}
	return f
}
func deskMailboxKey(name string, conf *store.MailConf) deskSourceKey {
	key := sourceKey(name, conf)
	key.interval = time.Duration(syncMinutes(conf)) * time.Minute
	key.connection = sha256.Sum256([]byte(strings.Join([]string{conf.Password, conf.ClientID, conf.Tenant, conf.EWSAuth, conf.EWSCA, conf.LoginRefused, conf.Connected}, "\x00")))
	return key
}

func (s *Server) readDeskFolders(key deskSourceKey, warm bool) ([]deskFolder, string) {
	if err := s.eng.RequireMailSource(key.name); err != nil {
		return nil, deskReadProblem(err)
	}
	data := &s.deskData
	data.initSlots.Do(func() { data.listSlots = make(chan struct{}, 4); data.warmSlots = make(chan struct{}, 2) })
	data.listSlots <- struct{}{}
	directory := new(ews.PreviewFolders)
	boxes, err := s.eng.DeskMailboxes(key.name, directory)
	var candidates []deskFolder
	<-data.listSlots
	if err != nil {
		return nil, deskReadProblem(err)
	}
	var result []deskFolder
	for _, b := range boxes {
		if !b.Selectable() || b.Name == "" {
			continue
		}
		f := folderLabel(b.Name, b.Attrs)
		n := b.Unread
		if f.icon == "file-pen" {
			n = b.Total
		}
		if n != nil && *n > 0 {
			f.badge = strconv.FormatUint(uint64(*n), 10)
		}
		f.directory = directory
		result = append(result, f)
		if warm && (f.icon == "inbox" || b.Total == nil || *b.Total > 0) {
			candidates = append(candidates, f)
		}
	}
	if len(candidates) > 0 {
		// Сначала входящие, затем папки с непрочитанными и основные разделы.
		slices.SortStableFunc(candidates, func(a, b deskFolder) int {
			if a.rank == 0 || b.rank == 0 {
				return cmp.Compare(a.rank, b.rank)
			}
			if (a.badge != "") != (b.badge != "") {
				if a.badge != "" {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.rank, b.rank)
		})
		go s.warmDeskPages(key, candidates)
		s.startMailHistory(key, candidates)
	}
	return result, ""
}

// При входе показываем папки, полученные при последней успешной проверке
// ящика. В фоне читаем актуальный список, независимо от настроек разбора.
func (s *Server) deskFolderMenu(doc *Document, screen string) {
	overview := screen == deskFoldersPage
	if overview {
		doc.Active, doc.ActiveTab, doc.Heading, doc.Layout = "inbox", deskFoldersPage, "Папки", "read"
		doc.ToolbarActions = []Action{{Action: "desk_refresh_folders", Label: "Обновить папки"}}
		if doc.pwaLive {
			doc.ToolbarActions[0].Action = "refresh"
		}
	}
	var current string
	if kind, code, ok := strings.Cut(screen, "~"); ok && (kind == mailClientScreen+"folder" || kind == mailClientScreen+"letter") {
		if pos, err := parseClientPosition(code, kind == mailClientScreen+"letter"); err == nil {
			current = pos.Account
		}
	}
	var boxes []Screen
	for _, scr := range doc.Screens {
		if scr.ID == "inbox" {
			boxes = scr.Children
			break
		}
	}
	configs := s.eng.DeskMailConfigs()
	s.watchDeskBoxes(configs)
	for i, sc := range boxes {
		name, ok := strings.CutPrefix(sc.ID, "inbox@")
		if !ok || name == "" {
			continue
		}
		conf := configs[name]
		if conf == nil {
			continue
		}
		key := deskMailboxKey(name, conf)
		var load func() ([]deskFolder, string)
		inbox := screen == "inbox" || screen == sc.ID
		connected := conf.Auth == store.AuthEWS || conf.Connected != "" || (conf.Host != "" && conf.Password != "" && conf.LastErr == "")
		routeErr := s.eng.RequireMailSource(name)
		if routeErr == nil && (overview || name == current || (inbox && connected)) {
			load = func() ([]deskFolder, string) { return s.readDeskFolders(key, inbox) }
		}
		result := s.deskData.folders.get(key, load)
		if current == name {
			doc.deskSource = key
		}
		names := slices.Clone(result.items)
		if result.loaded.IsZero() && conf.Connected != "" {
			for _, name := range conf.Folders {
				names = append(names, folderLabel(name, nil))
			}
		}
		if errors.Is(routeErr, engine.ErrSourceAssignedElsewhere) && !slices.ContainsFunc(names, func(f deskFolder) bool { return strings.EqualFold(f.name, "INBOX") }) {
			names = append(names, folderLabel("INBOX", nil))
		}
		section := Component{Type: "section", Title: name}
		if overview {
			status := result.problem
			if routeErr != nil {
				status = "Почту загружает другое устройство. Здесь доступны локальные копии."
			} else if result.loading {
				status = "Обновляем папки…"
				if doc.pwaLive {
					section.Style = "folders-loading"
				}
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
		slices.SortStableFunc(names, func(a, b deskFolder) int {
			if a.rank != b.rank {
				return cmp.Compare(a.rank, b.rank)
			}
			return strings.Compare(strings.ToLower(a.title), strings.ToLower(b.title))
		})
		names = slices.CompactFunc(names, func(a, b deskFolder) bool { return a.name == b.name })
		for _, info := range names {
			folder := info.name
			if folder == "" || strings.ContainsAny(folder, "\x00\r\n") {
				continue
			}
			if current == name {
				doc.deskTargets = append(doc.deskTargets, folder)
			}
			label := info.title
			pos := engine.MailPosition{Account: name, Folder: folder}
			target := mailClientScreen + "folder~" + clientPosition(pos)
			if errors.Is(routeErr, engine.ErrSourceAssignedElsewhere) && strings.EqualFold(folder, "INBOX") {
				target = sc.ID
			} else {
				boxes[i].Children = append(boxes[i].Children, Screen{ID: target, Title: label, Icon: info.icon, Badge: info.badge})
			}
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
	if doc.MailPage == nil {
		doc.ActiveTab = screen
	}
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
	if doc.deskLive {
		retry.Action = "desk_refresh_mail"
	}
	doc.Components = append(doc.Components, Component{Type: "row", Level: LevelWarn, Title: title, Caption: detail, Actions: []Action{retry}})
}

func (s *Server) warmDeskPages(key deskSourceKey, candidates []deskFolder) {
	data := &s.deskData
	accounts := len(s.eng.DeskMailConfigs())
	// Не вытесняем открытые пользователем письма фоновым обходом всех ящиков.
	limit := min(8, max(1, 24/max(1, accounts)))
	for _, f := range candidates[:min(len(candidates), limit)] {
		data.warmSlots <- struct{}{}
		cfg := s.eng.DeskMailConfigs()[key.name]
		if cfg == nil || deskMailboxKey(key.name, cfg) != key {
			<-data.warmSlots
			return
		}
		k := deskMailKey{source: key, folder: f.name, limit: defaultRows}
		data.mail.mu.Lock()
		row := data.mail.items[k]
		skip := row != nil && (row.ready != nil || time.Now().Before(row.next)) ||
			row == nil && (len(data.mail.items) >= deskMailSlots-8 || data.mail.bytes > deskMailBytes*3/4)
		data.mail.mu.Unlock()
		var err error
		if !skip && !cfg.Skipped(f.name) {
			_, err = s.readDeskPage(k, f.directory)
		}
		<-data.warmSlots
		if err != nil {
			return
		}
	}
}
