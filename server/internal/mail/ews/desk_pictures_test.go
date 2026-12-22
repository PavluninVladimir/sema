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
