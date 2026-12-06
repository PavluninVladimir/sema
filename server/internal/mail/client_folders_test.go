package mail

import (
	"fmt"
	"net"
	"strings"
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
	s := &Session{c: imapclient.New(conn, nil)}
	defer s.Close()
	if err := s.c.Login("test", "test").Wait(); err != nil {
		t.Fatal(err)
	}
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
}
