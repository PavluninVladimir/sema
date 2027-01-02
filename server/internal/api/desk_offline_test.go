package api

import (
	"context"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeskOfflineReconnect(t *testing.T) {
	s, st := testServer(t)
	const login = "local@example.org"
	office := ewstest.New(login, "local-fixture")
	defer office.Close()
	for i := 1; i <= 5; i++ {
		office.AddMessage("inbox", ewstest.Message(fmt.Sprintf("test%d@example.org", i), "a@example.org", login, fmt.Sprintf("subject %d", i), "local-body"), false, time.Now())
	}
	acc := &store.Account{Name: "offline", Email: login, Kind: store.AccountKindEWS, EWSURL: office.URL(), EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	key := deskMailKey{source: deskMailboxKey(acc.Name, s.eng.DeskMailConfig(acc.Name)), folder: "INBOX", limit: 2}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s.deskData.syncer.parent = ctx
	if _, problem := s.readDeskFolders(key.source, true); problem != "" {
		t.Fatal(problem)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		_, busy := s.deskData.offline.Load(offlineKey(key.source, "sync"))
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background sync timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	warm, ok := s.savedPage(key)
	if !ok || warm.total != 5 || len(warm.entries) != 2 {
		t.Fatal("missing background folder", warm.total)
	}
	for _, entry := range warm.entries {
		if _, ok := s.savedMessage(deskMailKey{source: key.source, folder: key.folder, validity: warm.validity, uid: entry.UID}); !ok {
			t.Fatal("missing background body")
		}
	}
	stop()
	if s.offlineTTL(key) == 0 {
		t.Fatal("cache disabled")
	}
	for range 2 {
		s.deskData.mail.forget(acc.Name, "")
		if err := s.syncMailFolder(context.Background(), key, nil); err != nil {
			t.Fatal(err)
		}
	}
	office.Close()
	s.deskData.mail.forget(acc.Name, "")
	key.source.connection[0] ^= 1
	seen := map[uint32]bool{}
	for {
		page, ok := s.savedPage(key)
		if !ok || page.total != 5 || len(page.entries) > 2 {
			t.Fatal("page", ok, page.total)
		}
		for _, entry := range page.entries {
			if seen[entry.UID] {
				t.Fatal("duplicate", entry.UID)
			}
			seen[entry.UID] = true
			k := deskMailKey{source: key.source, folder: key.folder, validity: page.validity, uid: entry.UID}
			msg, ok := s.savedMessage(k)
			if !ok || !strings.Contains(msg.Body.Text, "local-body") {
				t.Fatal("missing body", entry.UID, ok)
			}
			k.validity++
			if _, ok := s.savedMessage(k); ok {
				t.Fatal("old UID generation")
			}
		}
		if page.next == 0 {
			break
		}
		key.before, key.validity = page.next, page.validity
	}
	if len(seen) != 5 {
		t.Fatal(len(seen))
	}
	key.folder = "Archive"
	if _, ok := s.savedPage(key); ok {
		t.Fatal("folder leak")
	}
}
func TestDeskOfflineCalendar(t *testing.T) {
	s, st := testServer(t)
	acc, _, _ := demoExchange(t, time.Now())
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	e := calendar.Event{Calendar: "ews:" + acc.Name, ID: "occurrence-1", RemoteID: "two"}
	b, _, err := s.meetingContent(e)
	if err != nil || b.Text != "Повестка встречи" {
		t.Fatal(err, b.Text)
	}
	scope := deskMailboxKey(acc.Name, s.eng.DeskMailConfig(acc.Name))
	key := meetingObject(scope, e, "body")
	if !st.HasDeskObject(acc.Name, key) {
		t.Fatal("meeting was not saved")
	}
	scope.connection[0] ^= 1
	if key != meetingObject(scope, e, "body") {
		t.Fatal("duplicate after reconnection")
	}
	e.ID = "occurrence-2"
	if key == meetingObject(scope, e, "body") {
		t.Fatal("different occurrences merged")
	}
}

func TestDeskOfflineAttachment(t *testing.T) {
	s, st := testServer(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls.Add(1)
		if strings.Contains(string(raw), "GetAttachment") {
			fmt.Fprint(w, `<Envelope><Body><GetAttachmentResponse><ResponseMessages><GetAttachmentResponseMessage ResponseClass="Success"><Attachments><FileAttachment><AttachmentId Id="file1"/><Content>cGRm</Content></FileAttachment></Attachments></GetAttachmentResponseMessage></ResponseMessages></GetAttachmentResponse></Body></Envelope>`)
			return
		}
		fmt.Fprint(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><Items><Message><ItemId Id="exchange-1"/><Body BodyType="Text">Письмо</Body><Attachments><FileAttachment><AttachmentId Id="file1"/><Name>plan.pdf</Name><ContentType>application/pdf</ContentType><Size>3</Size></FileAttachment></Attachments></Message></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`)
	}))
	defer server.Close()
	acc := &store.Account{Name: "offline", Email: "a@example.org", Kind: store.AccountKindEWS, EWSURL: server.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: "a@example.org", Password: "dummy"}
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	k := deskMailKey{source: deskMailboxKey(acc.Name, s.eng.DeskMailConfig(acc.Name)), folder: "INBOX", validity: 1, uid: 91}
	for range 2 {
		if err := s.syncLetter(context.Background(), k, mail.FolderEntry{Fetched: mail.Fetched{UID: 91}, ExchangeID: "exchange-1"}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	server.Close()
	pos := engine.MailPosition{Account: acc.Name, Folder: k.folder, Validity: k.validity, UID: k.uid}
	file := s.localAttachment(pos, 0, fileToken("file1"))
	if calls.Load() != 2 || file == nil || string(file.Data) != "pdf" || file.Filename != "plan.pdf" || s.localAttachment(pos, 0, "wrong") != nil {
		t.Fatal("file replay", calls.Load(), file)
	}
}
