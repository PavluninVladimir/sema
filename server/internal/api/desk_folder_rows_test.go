package api

import (
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/emersion/go-imap/v2"
	"testing"
	"time"
)

func TestDeskFolderPresentation(t *testing.T) {
	for _, test := range []struct {
		name  string
		attrs []imap.MailboxAttr
		icon  string
	}{{"INBOX", nil, "inbox"}, {"Archive", nil, "archive"}, {"Brouillons", []imap.MailboxAttr{imap.MailboxAttrDrafts}, "file-pen"}, {"Отправленные", nil, "send"}, {"Запланированные", nil, "clock"}, {"Удаленные", nil, "trash"}, {"RSS-каналы", nil, "rss"}, {"Журнал бесед", nil, "message-square"}, {"Нежелательная почта", nil, "ban"}, {"Заказы", nil, "folder"}} {
		if got := folderLabel(test.name, test.attrs); got.icon != test.icon || got.name != test.name {
			t.Fatal(got)
		}
	}
	s, _ := testServer(t)
	var d Document
	pos := engine.MailPosition{Account: "Проект", Folder: "INBOX"}
	s.deskFolderRows(&d, pos, 12, nil)
	if d.PanelKind != "mail" || len(d.Panel) != 0 || d.PanelTitle != "Входящие" {
		t.Fatal(d.PanelTitle)
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return day }
	entries := []mail.FolderEntry{{Fetched: mail.Fetched{UID: 51, Date: day.Add(-time.Hour), FromName: "Ирина", FromAddr: "a@example.org", Subject: "Сверка", MessageID: "a@b"}, Seen: true}, {Fetched: mail.Fetched{UID: 23, Date: day.Add(10 * time.Hour), Subject: "Re: Сверка", InReplyTo: []string{"a@b"}}, Starred: true}, {Fetched: mail.Fetched{UID: 87, Date: day.Add(-5 * time.Hour), Subject: "Сверка"}}}
	s.deskFolderRows(&d, pos, 12, entries)
	if len(d.Panel) != 3 || d.Panel[0].Meta != "10:00" || !d.Panel[0].Unread || !d.Panel[0].Starred || d.Panel[0].Group == "" || d.Panel[1].Group != d.Panel[0].Group || d.Panel[2].Group != "" || d.Panel[1].Title != "Ирина" || d.Panel[1].Preview != "a@example.org" || d.Panel[1].Unread {
		t.Fatal(d.Panel)
	}
}
