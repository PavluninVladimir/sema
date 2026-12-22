package ews

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeskPictureMixedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<Envelope><Body><GetAttachmentResponse><ResponseMessages>
 <GetAttachmentResponseMessage ResponseClass="Error"><ResponseCode>ErrorInvalidAttachmentId</ResponseCode></GetAttachmentResponseMessage>
 <GetAttachmentResponseMessage ResponseClass="Success"><Attachments>
 <FileAttachment><AttachmentId Id="broken"/><Content>????</Content></FileAttachment>
 <FileAttachment><AttachmentId Id="oversize"/><Content>YWJjZGVm</Content></FileAttachment>
 <FileAttachment><AttachmentId Id="ok"/><Content>YWJj</Content></FileAttachment>
 </Attachments></GetAttachmentResponseMessage></ResponseMessages></GetAttachmentResponse></Body></Envelope>`)
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.DeskFiles(context.Background(), []string{"broken", "oversize", "ok"}, 3)
	if err != nil || len(got) != 1 || string(got["ok"]) != "abc" {
		t.Fatal(got, err)
	}
	if got, err := c.DeskFiles(context.Background(), []string{"broken"}, 3); err == nil || len(got) != 0 {
		t.Fatal("failure lost", got, err)
	}
}

func TestDeskReadContentLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<Envelope><Body><GetItemResponse><ResponseMessages>
 <GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode>
 <Items><Message><ItemId Id="m1"/><Body BodyType="HTML">&lt;img src="img/photo.png"&gt;</Body><Attachments>
 <FileAttachment><AttachmentId Id="a1"/><ContentType>image/png</ContentType><ContentLocation>img/photo.png</ContentLocation></FileAttachment>
 </Attachments></Message></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`)
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	body, f, err := c.DeskRead(context.Background(), "m1")
	if err != nil || body.Type != "HTML" || len(f) != 1 || f[0].Location != "img/photo.png" || f[0].CID != "" || f[0].ID.ID != "a1" {
		t.Fatal(body, f, err)
	}
}
