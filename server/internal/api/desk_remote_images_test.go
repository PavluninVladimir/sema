package api

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
)

type imageTransport func(*http.Request) (*http.Response, error)

func (f imageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeskPictureConsent(t *testing.T) {
	s, _ := testServer(t)
	var calls atomic.Int32
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 9, 13))); err != nil {
		t.Fatal(err)
	}
	c := &s.deskData.images
	c.client = &http.Client{Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != "https://pictures.example/digest.png" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Error("wrong request", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b.Bytes()))}, nil
	})}
	original := mail.SanitizeHTML(`<p>Привет</p><img src="https://pictures.example/digest.png"><img src="https://pictures.example/digest.png"><img src="http://127.0.0.1:8080/secret"><img src="http://169.254.169.254/"><img src="http://[::1]/">`)
	screen := "mail-client:received~0~1~"
	render := func(sc string) *Document {
		doc := &Document{desk: true, deskLive: true}
		s.deskLetterContent(doc, sc, mail.FolderMessage{Body: mail.RichBody{HTML: original}}, "", "", false)
		return doc
	}
	doc := render(screen)
	if len(doc.Components) != 2 || doc.Components[0].Style != "mail-images" || len(doc.Components[0].Actions) != 1 || strings.Contains(doc.Components[1].Text, "<img") {
		t.Fatal("button must precede message", doc.Components)
	}
	act := doc.Components[0].Actions[0]
	other := screen + "other"
	for _, a := range []actionRequest{{Screen: screen, Target: act.Target}, {desk: true, Screen: other, Target: act.Target}, {desk: true, Screen: screen, Target: "https://pictures.example/digest.png"}} {
		a.Action = act.Action
		if _, err := s.deskRefresh(a); err == nil {
			t.Fatal("incorrect consent accepted", a)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("network before consent")
	}
	for range 2 {
		if _, err := s.execute(actionRequest{desk: true, Action: act.Action, Target: act.Target, Screen: screen}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(time.Second * 2)
	for {
		got := render(screen)
		if len(got.Components) == 1 && strings.Count(got.Components[0].Text, "data:image/png;base64,") == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing image", got.Components)
		}
		time.Sleep(time.Millisecond * 5)
	}
	if second := render(other); len(second.Components) != 2 || strings.Contains(second.Components[1].Text, "data:image") || calls.Load() != 1 {
		t.Fatal("cross-letter leak or duplicate download", calls.Load())
	}
}
