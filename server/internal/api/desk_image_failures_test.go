package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/netguard"
)

func TestDeskFailureReasons(t *testing.T) {
	const base = "https://mail.example/"
	client := &http.Client{Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("secret details"))}
		switch r.URL.Path {
		case "/big":
			res.ContentLength = mail.MaxPictureBytes + 1
		case "/chunked":
			res.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", mail.MaxPictureBytes+1)))
		case "/denied":
			res.StatusCode = 403
		case "/timeout":
			return nil, context.DeadlineExceeded
		case "/internal":
			return nil, netguard.ErrPrivateAddress
		case "/error":
			return nil, errors.New("secret details")
		}
		return res, nil
	})}
	for name, want := range map[string]string{"big": "2 МиБ", "chunked": "2 МиБ", "denied": "403", "timeout": "время ожидания", "internal": "внутренней сети", "error": "подключиться", "bad": "формат"} {
		addr := base + name + "?auth=secret"
		pics, issues := fetchDeskImages(client, []string{addr}, nil, 5000)
		why := issues.message()
		if len(pics) != 0 || !strings.Contains(why, want) || strings.Contains(why, "secret") || strings.Contains(why, "example") {
			t.Error(name, why)
		}
	}
	raw := "<img src='https://mail.example/denied'><img src='https://mail.example/internal'>"
	var c deskImageOffers
	bar, _ := c.offer("letter", raw, nil)
	o := c.items[bar.Actions[0].Target]
	o.images, o.issues = fetchDeskImages(client, o.urls, nil, o.limit)
	o.attempted = true
	bar, _ = c.offer("letter", raw, nil)
	if !strings.Contains(bar.Text, "0 из 2") || !strings.Contains(bar.Text, "403") || !strings.Contains(bar.Text, "внутренней сети") || strings.Contains(bar.Text, "лимит") || bar.Actions[0].Label != "Повторить" {
		t.Fatal(bar.Text)
	}
}
