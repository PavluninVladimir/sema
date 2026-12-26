package mail

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

func TestClientFoldersIMAP(t *testing.T) {
	memory := imapmemserver.New()
	user := imapmemserver.NewUser("test", "test")
	for _, folder := range []string{"INBOX", "Archive", "Trash", "Sent"} {
		if err := user.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	memory.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		InsecureAuth: true,
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return memory.NewSession(), nil, nil
		},
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	debug := &imapTestTranscript{}
	s := &Session{c: imapclient.New(conn, &imapclient.Options{DebugWriter: debug})}
	defer s.Close()
	if err := s.c.Login("test", "test").Wait(); err != nil {
		t.Fatal(err)
	}
	t.Run("список для разбора берётся одной командой", func(t *testing.T) {
		start := debug.count("LIST")
		boxes, sent, server, err := s.ScanMailboxes("Archive", true)
		if err != nil || len(boxes) != 2 || !sent["Sent"] || server["Trash"] != FolderTrash {
			t.Fatalf("классификация папок: %v, %v, %v, %v", boxes, sent, server, err)
		}
		if requests := debug.count("LIST") - start; requests != 1 {
			t.Fatalf("запросов списка %d, ожидался один", requests)
		}
	})
	t.Run("в пустой папке нет поиска UID", func(t *testing.T) {
		start := debug.count("UID SEARCH")
		uids, err := s.UIDsIn("Sent")
		if err != nil || len(uids) != 0 {
			t.Fatalf("пустая папка: %v, %v", uids, err)
		}
		if requests := debug.count("UID SEARCH") - start; requests != 0 {
			t.Fatalf("пустая папка вызвала %d поисков UID", requests)
		}
	})
	body := "From: sender@example.test\r\nTo: to@example.test\r\nMessage-ID: <manual@example.test>\r\nSubject: Manual\r\n\r\nHello"
	for i, content := range []string{body, strings.ReplaceAll(body, "manual@", "other@")} {
		cmd := s.c.Append("INBOX", int64(len(content)), nil)
		if _, err := fmt.Fprint(cmd, content); err != nil {
			t.Fatalf("письмо %d: %v", i, err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("Desk reads the actual mailbox tree and counts", func(t *testing.T) {
		const name = "Проект Альфа — 27"
		if err := user.Create(name, nil); err != nil {
			t.Fatal(err)
		}
		before := debug.count("LIST")
		boxes, err := s.DeskMailboxes()
		if err != nil || len(boxes) != 5 || debug.count("LIST")-before != 1 {
			t.Fatal(err, boxes)
		}
		found, counted := false, false
		for _, box := range boxes {
			if box.Name == name {
				found = true
			}
			if box.Name == "INBOX" && box.Total != nil && *box.Total == 2 && box.Unread != nil && *box.Unread == 2 {
				counted = true
			}
		}
		if !found || !counted {
			t.Fatalf("server data missing. folder=%t counts=%t", found, counted)
		}
	})
	t.Run("Desk reads HTML without downloading files or setting Seen", func(t *testing.T) {
		const raw = "From: sender@example.test\r\nTo: to@example.test\r\nMessage-ID: <desk@test>\r\nSubject: Mixed\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=test\r\n\r\n" +
			"--test\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<b>Hello</b><img src=\"cid:logo@test\">\r\n" +
			"--test\r\nContent-Type: image/png; name=logo.png\r\nContent-ID: <logo@test>\r\nContent-Disposition: inline; filename=logo.png\r\n\r\nbadimage\r\n" +
			"--test\r\nContent-Type: text/plain; name=notes.txt\r\nContent-Disposition: attachment; filename=notes.txt\r\n\r\nMUST_NOT_FETCH\r\n" +
			"--test\r\nContent-Type: text/calendar; charset=utf-8; name=reply.ics\r\nContent-Disposition: attachment; filename=reply.ics\r\n\r\n" + calendarFixture + "--test--\r\n"
		cmd := s.c.Append("Archive", int64(len(raw)), nil)
		if _, err := fmt.Fprint(cmd, raw); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		info, err := cmd.Wait()
		if err != nil {
			t.Fatal(err)
		}
		debug.mu.Lock()
		start := debug.buf.Len()
		debug.mu.Unlock()
		msg, err := s.DeskOpen("Archive", uint32(info.UID), info.UIDValidity)
		if err != nil || !strings.Contains(msg.Body.HTML, "<b>Hello</b>") || !strings.Contains(msg.Body.Text, "Hello") || len(msg.Parts) != 3 || msg.Parts[2].Name != "reply.ics" || !msg.Parts[0].Inline || msg.Parts[1].Name != "notes.txt" || msg.Parts[1].Inline || len(msg.Pictures) != 0 {
			t.Fatalf("%+v %v", msg, err)
		}
		_, entries, err := s.FolderEntries("Archive", 5)
		if err != nil || len(entries) != 1 || entries[0].Seen {
			t.Fatal(err, entries)
		}
		debug.mu.Lock()
		defer debug.mu.Unlock()
		if strings.Contains(debug.buf.String()[start:], "MUST_NOT_FETCH") || strings.Contains(debug.buf.String()[start:], "BEGIN:VCALENDAR") {
			t.Fatal("downloaded attachment on open")
		}
	})
	t.Run("Desk reads a related image by Content-Location", func(t *testing.T) {
		const raw = "From: demo@example.org\r\nSubject: Photo\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=r\r\n\r\n" +
			"--r\r\nContent-Type: text/html\r\n\r\n<p>Hello</p><img src=\"https://example.org/logo.png\">\r\n" +
			"--r\r\nContent-Type: image/png; name=logo.png\r\nContent-Location: https://example.org/logo.png\r\nContent-Transfer-Encoding: base64\r\n\r\n" + deskPNG + "\r\n--r--\r\n"
		cmd := s.c.Append("Archive", int64(len(raw)), nil)
		if _, err := fmt.Fprint(cmd, raw); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		info, err := cmd.Wait()
		if err != nil {
			t.Fatal(err)
		}
		msg, err := s.DeskOpen("Archive", uint32(info.UID), info.UIDValidity)
		if err != nil || len(msg.Pictures) != 1 || len(msg.Parts) != 1 || !msg.Parts[0].Inline || len(ExternalPictures(msg.Body.HTML)) > 0 || !strings.Contains(DisplayPictures(msg.Body.HTML, msg.Pictures), "<img") {
			t.Fatal(err, msg.Body.HTML, len(msg.Pictures), msg.Parts)
		}
	})
	validity, entries, err := s.FolderEntries("INBOX", 50)
	if err != nil || len(entries) != 2 || entries[0].UID <= entries[1].UID {
		t.Fatalf("письма: %+v, %v", entries, err)
	}
	inboxValidity, uids, err := s.InboxUIDs()
	if err != nil || inboxValidity != validity || len(uids) != 2 || uids[0] != imap.UID(entries[0].UID) {
		t.Fatalf("позиции INBOX: %d, %v, %v", inboxValidity, uids, err)
	}
	headers, err := s.InboxEnvelopes(uids[:1])
	if err != nil || len(headers) != 1 || headers[0].MessageID != entries[0].MessageID || headers[0].Snippet != "" {
		t.Fatalf("конверт INBOX: %+v, %v", headers, err)
	}
	uid := entries[1].UID
	if err := s.ChangeFolderFlag("INBOX", uid, validity, "star"); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeFolderFlag("INBOX", uid, validity, "read"); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeFolderFlag("INBOX", uid, validity+100, "unstar"); err == nil {
		t.Fatal("принята отметка для старого UIDVALIDITY")
	}
	entry, err := s.OpenFolderMessage("INBOX", uid, validity, true, false)
	if err != nil || !entry.Starred || !entry.Seen || !strings.Contains(entry.Body.Text, "Hello") {
		t.Fatalf("письмо: %+v, %v", entry, err)
	}
	if err := s.MoveFolderEntry("INBOX", uid, validity, "Trash"); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveFolderEntry("INBOX", uid, validity, "Archive"); err == nil {
		t.Fatal("устаревшая позиция принята повторно")
	}
	_, inbox, err := s.FolderEntries("INBOX", 50)
	if err != nil || len(inbox) != 1 || inbox[0].UID == uid {
		t.Fatalf("входящие: %+v, %v", inbox, err)
	}
	_, trash, err := s.FolderEntries("Trash", 50)
	if err != nil || len(trash) != 1 || trash[0].MessageID != entry.MessageID {
		t.Fatalf("корзина: %+v, %v", trash, err)
	}
	folder, found, err := s.SentCopy("<manual@example.test>")
	if err != nil || found || folder != "Sent" {
		t.Fatalf("исходящая папка до записи: %q, %t, %v", folder, found, err)
	}
	if err := s.AppendSentCopy(folder, []byte(body)); err != nil {
		t.Fatal(err)
	}
	_, found, err = s.SentCopy("<manual@example.test>")
	if err != nil || !found {
		t.Fatalf("исходящая копия отсутствует: %v", err)
	}
	t.Run("продолжение папки при изменении состава", func(t *testing.T) {
		if err := user.Create("History", nil); err != nil {
			t.Fatal(err)
		}
		add := func(n int) {
			data := fmt.Sprintf("From: a@example.test\r\nTo: b@example.test\r\nSubject: %d\r\nMessage-ID: <test%d@example.test>\r\n\r\nbody", n, n)
			cmd := s.c.Append("History", int64(len(data)), nil)
			if _, err := fmt.Fprint(cmd, data); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		}
		for i := 1; i <= 123; i++ {
			add(i)
		}
		first, err := s.FolderPage("History", 50, 0, 0)
		if err != nil || first.Total != 123 || len(first.Entries) != 50 || first.Next != 74 {
			t.Fatal(first, err)
		}
		add(124)
		second, err := s.FolderPage("History", 50, first.Validity, first.Next)
		if err != nil || second.Total != 124 || len(second.Entries) != 50 || second.Next != 24 || second.Entries[0].UID != 73 {
			t.Fatal(second, err)
		}
		if _, err = s.FolderPage("History", 50, first.Validity+1, first.Next); err == nil {
			t.Fatal("stale generation")
		}
		if err := s.MoveFolderEntry("History", first.Next, first.Validity, "Archive"); err != nil {
			t.Fatal(err)
		}
		again, err := s.FolderPage("History", 50, first.Validity, first.Next)
		if err != nil || len(again.Entries) != 50 || again.Entries[0].UID != 73 || again.Next != 24 {
			t.Fatal(again, err)
		}
		last, err := s.FolderPage("History", 50, first.Validity, again.Next)
		if err != nil || len(last.Entries) != 23 || last.Next != 0 || last.Entries[0].Seen {
			t.Fatal(last, err)
		}
		expected := uint32(123)
		for _, batch := range []HeaderPage{first, again, last} {
			for _, msg := range batch.Entries {
				if msg.UID != expected || msg.Seen {
					t.Fatalf("expected unread UID %d, got %d (seen=%t)", expected, msg.UID, msg.Seen)
				}
				expected--
			}
		}
		if expected != 0 {
			t.Fatal("missing messages", expected)
		}

	})

	t.Run("календарный ответ без text/plain", func(t *testing.T) {
		raw := "From: anna@example.org\r\nSubject: =?koi8-r?B?RGVjbGluZWQ6IPDMwc4=?=\r\n =?koi8-r?Q?s2.0?=\r\nMIME-Version: 1.0\r\nContent-Type: text/calendar; charset=utf-8; method=REPLY\r\n\r\n" + calendarFixture
		cmd := s.c.Append("Sent", int64(len(raw)), nil)
		if _, err := fmt.Fprint(cmd, raw); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		info, err := cmd.Wait()
		if err != nil {
			t.Fatal(err)
		}
		msg, err := s.DeskOpen("Sent", uint32(info.UID), info.UIDValidity)
		if err != nil || msg.Subject != "Declined: Планs2.0" || !strings.Contains(msg.Body.Text, "Отклонено · Анна Иванова") || strings.Contains(msg.Body.Text, "VCALENDAR") {
			t.Fatalf("DeskOpen: %+v %v", msg, err)
		}
		rich, err := s.FetchRichIn("Sent", []uint32{uint32(info.UID)})
		if err != nil || rich[uint32(info.UID)].Text != msg.Body.Text {
			t.Fatal(err, rich)
		}
		rows, err := s.FetchByUIDs([]imap.UID{info.UID})
		if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Snippet, "Отклонено") || rows[0].Subject != msg.Subject {
			t.Fatal(err, rows)
		}
		_, entries, err := s.FolderEntries("Sent", 5)
		if err != nil || len(entries) == 0 || entries[0].Seen || entries[0].Subject != msg.Subject {
			t.Fatal(err, entries)
		}
	})
}

type imapTestTranscript struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (d *imapTestTranscript) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buf.Write(p)
}

func (d *imapTestTranscript) count(command string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, line := range strings.Split(d.buf.String(), "\n") {
		if _, rest, ok := strings.Cut(line, " "); ok && strings.HasPrefix(line, "T") && strings.HasPrefix(rest, command+" ") {
			n++
		}
	}
	return n
}
