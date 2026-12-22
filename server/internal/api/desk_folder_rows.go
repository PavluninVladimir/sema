package api

import (
	"fmt"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Только конверты уже запрошенной страницы. Ключ просмотра включает UIDVALIDITY,
// а для связи ответов используем заголовки Message-ID и In-Reply-To.
func (s *Server) deskFolderRows(doc *Document, box engine.MailPosition, validity uint32, entries []mail.FolderEntry) {
	doc.PanelKind, doc.PanelTitle = "mail", folderLabel(box.Folder, nil).title
	doc.Heading = "Почта"
	doc.Active = mailClientScreen + "folder~" + clientPosition(box)
	doc.ActiveTab = doc.Active
	doc.ToolbarMenu = []Action{{Action: "desk_refresh_mail", Label: "Обновить папку"}}
	doc.Components = []Component{{Type: "text", Style: "mail-empty", Text: "Письмо не выбрано"}}
	if len(entries) == 0 {
		doc.Components[0].Text = "В папке нет писем"
		return
	}
	slices.SortStableFunc(entries, func(a, b mail.FolderEntry) int { return b.Date.Compare(a.Date) })
	page := make([]*store.Message, len(entries))
	for i, it := range entries {
		ids := append(slices.Clone(it.Refs), it.InReplyTo...)
		page[i] = &store.Message{ID: int64(it.UID), Account: box.Account, MessageID: it.MessageID, Refs: strings.Join(ids, " ")}
	}
	groups := deskThreads(page)
	now := s.calendarTime().Local()
	today := now.Format("2006-01-02")
	for i, entry := range entries {
		box.Validity, box.UID = validity, entry.UID
		from, email := strings.TrimSpace(entry.FromName), strings.TrimSpace(entry.FromAddr)
		if from == "" || strings.EqualFold(from, email) {
			from, email = email, ""
		}
		if from == "" {
			from = "Без отправителя"
		}
		stamp := ""
		if !entry.Date.IsZero() {
			stamp = entry.Date.Local().Format("02.01.06")
			if entry.Date.Local().Format("2006-01-02") == today {
				stamp = entry.Date.Local().Format("15:04")
			}
		}
		group := ""
		if groups[i] != "" {
			group = fmt.Sprintf("%s:%d:%s", doc.Active, validity, groups[i])
		}
		doc.Panel = append(doc.Panel, PanelItem{DayLabel: deskMailDay(entry.Date, now), ID: mailClientScreen + "letter~" + clientPosition(box), Title: from, Subtitle: subjectOr(entry.Subject), Preview: email, Kind: "letter", Group: group, Meta: stamp, Unread: !entry.Seen, Starred: entry.Starred})
	}
}
