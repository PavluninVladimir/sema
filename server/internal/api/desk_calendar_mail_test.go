package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskArchivedCalendarReply(t *testing.T) {
	s, st := testServer(t)
	a := &store.Account{Name: "Test", Email: "me@example.org", Login: "me@example.org", Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	// An old preview was folded to one line, clipped and lost the =DE in DECLINED.
	const snippet = "BEGIN:VCALENDAR METHOD:REPLY PRODID:Microsoft Exchange Server 2010 VERSION:2.0 BEGIN:VTIMEZONE DTSTART:16010101T000000 END:VTIMEZONE BEGIN:VEVENT ATTENDEE;PARTSTAT CLINED;CN=Анна Иванова:MA ILTO:anna@example.org COMMENT;LANGUAGE=ru-RU:\\n UID:123456 RECURRENCE-ID;TZID=Russian Standard Time:20261231T110000 SUMMARY;LANGUAGE=ru-RU:Declined: План DTSTART;TZID=Russian Standard Time:20261231T110000 DTEND;TZID=Russian Standard Time:20261231T120000 STATUS:CONFIRMED SEQUENCE:6 LOCATION;LANGUAGE=ru-RU:"
	const title = "=?koi8-r?B?RGVjbGluZWQ6IPDMwc4=?= =?koi8-r?Q?=5F2.0?="
	m := &store.Message{Account: a.Name, MessageID: "reply41@example.org", Subject: title, Date: time.Now(), Snippet: snippet, Status: store.StatusInboxOK, Direction: "in"}
	if err := st.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreenForPhone(deskLetterAddress(0, m.ID, a.Name), "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Panel) != 1 || doc.Panel[0].Subtitle != "Declined: План_2.0" || doc.Panel[0].Title != "Анна Иванова" || strings.Contains(doc.Panel[0].Preview, "VCALENDAR") {
		t.Fatalf("panel: %+v", doc.Panel)
	}
	var content string
	for _, c := range doc.Components {
		content += c.Text + " " + c.Subtitle + "\n"
	}
	for _, want := range []string{"Declined: План_2.0", "Анна Иванова", "Отклонено", "31.12.2026", "11:00–12:00", "Москва"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in %s", want, content)
		}
	}
	if strings.Contains(content, "VCALENDAR") || strings.Contains(content, "CONFIRMED") {
		t.Fatal(content)
	}
	d, err := s.eng.DraftFromArchive(m.ID, "reply")
	if err != nil || d.Subject != "Declined: План_2.0" || strings.Contains(d.Content.Text, "VCALENDAR") || !strings.Contains(d.Content.Text, "Отклонено") || d.Content.To != "" {
		t.Fatal(err, d)
	}
	old, err := st.Message(m.ID)
	if err != nil || old.Subject != title || old.Snippet != snippet || old.FromAddr != "" {
		t.Fatal(err, old)
	}
}

func TestDeskExchangeCalendarReply(t *testing.T) {
	s, st := testServer(t)
	const login = "me@example.org"
	o := ewstest.New(login, "local-fixture")
	defer o.Close()
	const ical = "BEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nBEGIN:VEVENT\r\nATTENDEE;CN=Анна;PARTSTAT=ACCEPTED:mailto:anna@example.org\r\nSUMMARY:План\r\nDTSTART:20261231T080000Z\r\nDTEND:20261231T090000Z\r\nCOMMENT:Спасибо!\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	const headers = "From: anna@example.org\r\nTo: me@example.org\r\nSubject: =?koi8-r?B?8MzBzg==?= =?koi8-r?Q?_2.0?=\r\nMessage-ID: <desk-calendar@example.org>\r\nMIME-Version: 1.0\r\nContent-Type: text/calendar; charset=utf-8; method=REPLY\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	id := o.AddMessage("inbox", headers+base64.StdEncoding.EncodeToString([]byte(ical)), false, time.Now())
	var native, mime atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("item:Body")) {
			native.Add(1)
			fmt.Fprintf(w, "<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass=\"Success\"><ResponseCode>NoError</ResponseCode><Items><MeetingResponse><ItemId Id=\"%s\"/><Body BodyType=\"Text\"/></MeetingResponse></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>", id)
			return
		}
		if bytes.Contains(raw, []byte("IncludeMimeContent")) {
			mime.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		o.Config.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	a := &store.Account{Name: "Test", Email: login, Kind: store.AccountKindEWS, EWSURL: proxy.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: "local-fixture"}
	if err := st.SaveAccounts([]*store.Account{a}); err != nil {
		t.Fatal(err)
	}
	folder, err := s.buildScreenForPhone(mailClientScreen+"folder~"+clientPosition(engine.MailPosition{Account: a.Name, Folder: "INBOX"}), "", "", 0, false, false, deskLayout)
	if err != nil || len(folder.Panel) != 1 || folder.Panel[0].Subtitle != "План 2.0" || mime.Load() != 0 {
		t.Fatalf("folder: %+v %v MIME %d", folder.Panel, err, mime.Load())
	}
	d, err := s.buildScreenForPhone(folder.Panel[0].ID, "", "", 0, false, false, deskLayout)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, c := range d.Components {
		text += c.Text
	}
	if d.Heading != "План 2.0" || native.Load() != 1 || mime.Load() != 1 || !strings.Contains(text, "Принято · Анна") || !strings.Contains(text, "08:00–09:00 (UTC)") || !strings.Contains(text, "Спасибо!") || strings.Contains(text, "VCALENDAR") {
		t.Fatalf("heading=%q text=%q native=%d MIME=%d", d.Heading, text, native.Load(), mime.Load())
	}
}
