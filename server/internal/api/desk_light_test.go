package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeskLightExchange(t *testing.T) {
	s, st := testServer(t)
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	var requests, other atomic.Int32
	gate := make(chan struct{})
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		q := string(raw)
		requests.Add(1)
		switch {
		case strings.Contains(q, "item:Body") && strings.Contains(q, `Id="exchange-1"`) && !strings.Contains(q, "IncludeMimeContent"):
			fmt.Fprintf(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><Items><Message><ItemId Id="%s"/><Body BodyType="HTML"><![CDATA[<h2>План переезда</h2><p>Коллеги, в пятницу встречаемся в <strong>новом офисе</strong>.</p><table><tr><th>Время</th><th>Что запланировано</th></tr><tr><td>10:00</td><td>Выдача пропусков</td></tr><tr><td>11:30</td><td>Обзор рабочих мест</td></tr></table><p>Схема проезда во вложении.</p><img src="cid:logo@example.org"><img src="https://invalid.example/pixel"><script>bad()</script>]]></Body><Attachments><FileAttachment><AttachmentId Id="inline-1"/><Name>letter.png</Name><ContentType>image/png</ContentType><ContentId>logo@example.org</ContentId><Size>740</Size></FileAttachment><FileAttachment><AttachmentId Id="pdf-2"/><Name>Схема проезда.pdf</Name><ContentType>application/pdf</ContentType><Size>65472</Size></FileAttachment><FileAttachment><AttachmentId Id="signature-3"/><Name>smime.p7s</Name><ContentType>application/pkcs7-signature</ContentType><Size>1300</Size></FileAttachment></Attachments></Message></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`, "exchange-1")
		case strings.Contains(q, `Id="inline-1"`) && !strings.Contains(q, "pdf-2"):
			select {
			case <-gate:
			case <-time.After(4 * time.Second):
				return
			}
			fmt.Fprintf(w, `<Envelope><Body><GetAttachmentResponse><ResponseMessages><GetAttachmentResponseMessage ResponseClass="Success"><Attachments><FileAttachment><AttachmentId Id="%s"/><Content>%s</Content></FileAttachment></Attachments></GetAttachmentResponseMessage></ResponseMessages></GetAttachmentResponse></Body></Envelope>`, "inline-1", base64.StdEncoding.EncodeToString(b.Bytes()))
		case strings.Contains(q, `Id="pdf-2"`):
			fmt.Fprintf(w, `<Envelope><Body><GetAttachmentResponse><ResponseMessages><GetAttachmentResponseMessage ResponseClass="Success"><Attachments><FileAttachment><AttachmentId Id="%s"/><Content>%s</Content></FileAttachment></Attachments></GetAttachmentResponseMessage></ResponseMessages></GetAttachmentResponse></Body></Envelope>`, "pdf-2", "cGRm")
		default:
			other.Add(1)
			w.WriteHeader(400)
		}
	}))
	t.Cleanup(server.Close)
	acc := &store.Account{Name: "Тест", Email: "a@example.org", Kind: store.AccountKindEWS, EWSURL: server.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: "a@example.org", Password: "dummy"}
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	k := deskMailboxKey(acc.Name, s.eng.DeskMailConfigs()[acc.Name])
	pos := engine.MailPosition{Account: acc.Name, Folder: "INBOX", Validity: 1, UID: 91}
	_, err := s.deskData.mail.read(deskMailKey{k, "INBOX", 0, 0, 100, 0}, func() (deskMailValue, error) {
		return deskMailValue{validity: 1, entries: []mail.FolderEntry{{Fetched: mail.Fetched{UID: 91, MessageID: "<desk-light@example.test>", Subject: "Тест"}, ExchangeID: "exchange-1"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() *Document {
		doc := &Document{desk: true, deskLive: true, deskSource: k}
		if err := s.buildClientFolderLetter(doc, pos, clientPosition(pos), ""); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	start := time.Now()
	first := read()
	indexed, err := st.SearchCore(context.Background(), store.CoreFilter{Sources: []string{"mail"}, Scope: acc.Name}, "пропусков", "", nil, 2)
	if err != nil || len(indexed) != 1 || indexed[0].Ref != "desk-light@example.test" {
		t.Fatal("missing live body in index", indexed, err)
	}
	if len(first.Components) < 6 || first.Components[1].Style != "mail-images" || first.Components[2].Level != "inline-pending" || first.Components[2].Meta != "mail-images-loading" || first.Components[2].Style != "mail-html" || !strings.Contains(first.Components[2].Text, "<table>") || strings.Contains(first.Components[2].Text, "https:") || strings.Contains(first.Components[2].Text, "bad()") {
		t.Fatal("missing or unsafe HTML", first.Components)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("blocked on inline attachments")
	}
	t.Logf("HTML before inline download: %v", time.Since(start))
	if !first.Components[3].Expanded || first.Components[3].Children[0].Subtitle != "Схема проезда.pdf" || first.Components[4].Expanded || first.Components[5].Expanded {
		t.Fatal("incorrect groups")
	}
	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(read().Components[2].Text, "data:image/png;base64,") {
		if time.Now().After(deadline) {
			t.Fatal("missing picture", requests.Load(), other.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	start = time.Now()
	for range 10 {
		read()
	}
	if requests.Load() != 2 || other.Load() != 0 {
		t.Fatal("duplicate/extra requests", requests.Load(), other.Load())
	}
	t.Logf("10 repeat reads: %v; no additional requests", time.Since(start))
	if _, err := s.deskExchangeAttachment(pos, 0, fileToken("pdf-2")); err == nil {
		t.Fatal("file mismatch")
	}
	f, err := s.deskExchangeAttachment(pos, 1, fileToken("pdf-2"))
	if err != nil || string(f.Data) != "pdf" || requests.Load() != 3 {
		t.Fatal(err)
	}
}
