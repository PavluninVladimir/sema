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

func TestDeskPictureLargeDigestRetry(t *testing.T) {
	// A noisy photograph used to take up most of the entire message budget.
	img := image.NewRGBA(image.Rect(0, 0, 500, 500))
	seed := uint32(42)
	for i := range img.Pix {
		seed = 1664525*seed + 1013904223
		img.Pix[i] = byte(seed >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	client := &http.Client{Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		code := 200
		if r.URL.Path == "/missing" {
			code = 404
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
	})}
	raw := `<table><tr><td>Фото</td></tr></table>`
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "missing", "a"} {
		raw += `<img src="https://img.example/` + name + `">`
	}
	urls := mail.ExternalPictures(raw)
	pics, reason := fetchDeskImages(client, urls, nil, mail.PictureLimit(raw))
	if len(pics) != 8 || calls.Load() != 9 {
		t.Fatal(len(pics), calls.Load())
	}
	out := mail.DisplayPictures(raw, pics)
	if len(out) > 2<<20 || strings.Count(out, "<img") != 9 || strings.Contains(out, "https://") {
		t.Fatal("pictures lost", len(out), strings.Count(out, "<img"))
	}
	again, retry := fetchDeskImages(client, urls, pics, mail.PictureLimit(raw))
	if !strings.Contains(reason.message(), "HTTP 404") || retry.message() != reason.message() {
		t.Fatal(reason, retry)
	}
	if len(again) != 8 || calls.Load() != 10 {
		t.Fatal("successful downloads repeated", len(again), calls.Load())
	}
}
