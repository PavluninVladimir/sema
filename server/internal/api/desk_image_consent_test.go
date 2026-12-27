package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/netguard"
)

func waitDeskImages(t *testing.T, c *deskImageOffers, screen, raw string) (Component, map[string]string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		bar, pics := c.offer(screen, raw, nil)
		if bar.Meta != "mail-images-loading" {
			return bar, pics
		}
		if time.Now().After(deadline) {
			t.Fatal("загрузка не завершилась")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestDeskPrivateImageConsent(t *testing.T) {
	const screen = "mail-client:received~0~1~"
	const raw = `<img src="https://jira.example/logo.png?token=hidden"><img src="https://JIRA.EXAMPLE:443/icon"><img src="https://news.example/cover"><img src="https://cdn.example/tick">`
	var public, private atomic.Int32
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 9, 13))); err != nil {
		t.Fatal(err)
	}
	success := func() *http.Response {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b.Bytes()))}
	}
	s, _ := testServer(t)
	c := &s.deskData.images
	c.client = &http.Client{Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
		public.Add(1)
		if r.URL.Host == "cdn.example" {
			return success(), nil
		}
		return nil, netguard.ErrPrivateNetwork
	})}
	c.privateClient = func(name string) *http.Client {
		if name != "jira.example" {
			t.Fatalf("выбран другой узел %q", name)
		}
		return &http.Client{Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
			if !strings.EqualFold(r.URL.Hostname(), name) || r.Method != "GET" || r.Referer() != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("некорректный запрос")
			}
			private.Add(1)
			return success(), nil
		})}
	}
	first, _ := c.offer(screen, raw, nil)
	token := first.Actions[0].Target
	if len(first.Actions) != 1 || public.Load()+private.Load() != 0 {
		t.Fatal(first)
	}
	if err := c.start(screen, token); err != nil {
		t.Fatal(err)
	}
	bar, pics := waitDeskImages(t, c, screen, raw)
	if len(bar.Actions) != 2 || len(pics) != 1 || public.Load() != 4 || private.Load() != 0 {
		t.Fatal(bar, public.Load(), private.Load())
	}
	serialized, _ := json.Marshal(bar)
	if strings.Contains(string(serialized), "hidden") || strings.Contains(string(serialized), "logo.png") || !strings.Contains(bar.Text, "1 из 4") {
		t.Fatal(string(serialized))
	}
	a := bar.Actions[0]
	if !strings.Contains(a.Label, "jira.example") || !strings.Contains(a.Confirm, "https://jira.example") || a.ConfirmOK == "" || strings.Contains(a.Target, "jira.example") {
		t.Fatal(a)
	}
	for _, req := range []actionRequest{{Screen: screen, Target: a.Target}, {desk: true, Screen: screen + "new", Target: a.Target}, {desk: true, Screen: screen, Target: token + ".jira.example"}, {desk: true, Screen: screen, Target: token + ".https://jira.example/a"}} {
		req.Action = a.Action
		if _, err := s.deskRefresh(req); err == nil {
			t.Fatal("ошибочно разрешено", req)
		}
	}
	if err := c.start(screen, token); err != nil {
		t.Fatal(err)
	}
	if public.Load() != 4 || private.Load() != 0 {
		t.Fatal("обычный повтор запросил частные картинки")
	}
	if _, err := s.execute(actionRequest{Action: a.Action, Target: a.Target, Screen: screen, desk: true}); err != nil {
		t.Fatal(err)
	}
	bar, pics = waitDeskImages(t, c, screen, raw)
	if len(pics) != 3 || len(bar.Actions) != 1 || !strings.Contains(bar.Actions[0].Label, "news.example") || private.Load() != 2 || public.Load() != 4 {
		t.Fatal(bar, private.Load(), public.Load())
	}
	if err := c.start(screen, a.Target); err == nil {
		t.Fatal("повтор разрешения")
	}
	if _, other := c.offer(screen+"other", raw, nil); len(other) != 0 {
		t.Fatal("картинки утекли в другое письмо")
	}
	remaining := bar.Actions[0]
	c.offer(screen, raw+"changed", nil)
	if err := c.start(screen, remaining.Target); err == nil {
		t.Fatal("содержимое письма изменилось")
	}
}

func TestDeskImagePermissionExpiresAndRetries(t *testing.T) {
	const raw = `<img src="https://jira.example/logo.png">`
	const screen = "letter"
	var c deskImageOffers
	c.client = &http.Client{Transport: imageTransport(func(*http.Request) (*http.Response, error) { return nil, netguard.ErrPrivateNetwork })}
	c.privateClient = func(string) *http.Client {
		return &http.Client{Transport: imageTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
		})}
	}
	first, _ := c.offer(screen, raw, nil)
	token := first.Actions[0].Target
	if err := c.start(screen, token); err != nil {
		t.Fatal(err)
	}
	bar, _ := waitDeskImages(t, &c, screen, raw)
	if len(bar.Actions) != 1 {
		t.Fatal(bar)
	}
	old := bar.Actions[0].Target
	p := c.items[token].permissions["jira.example"]
	p.issued = time.Now().Add(-6 * time.Minute)
	c.items[token].permissions["jira.example"] = p
	if err := c.start(screen, old); err == nil {
		t.Fatal("просроченная команда")
	}
	bar, _ = c.offer(screen, raw, nil)
	target := bar.Actions[0].Target
	if err := c.start(screen, target); err != nil {
		t.Fatal(err)
	}
	bar, _ = waitDeskImages(t, &c, screen, raw)
	if !strings.Contains(bar.Text, "403") || len(bar.Actions) != 1 || bar.Actions[0].Target == target || bar.Actions[0].Confirm == "" {
		t.Fatal(bar)
	}
	if err := c.start(screen, target); err == nil {
		t.Fatal("повтор после отказа")
	}
}

func TestDeskNoPrivateImageExceptionForUnsafeURL(t *testing.T) {
	for _, addr := range []string{"http://jira.example/a", "https://127.0.0.1/a", "https://jira.example:8443/a", "https://[fd00::1]/a", "https://user:pass@jira.example/a"} {
		if server := internalImageServer(addr, netguard.ErrPrivateNetwork); server != "" {
			t.Fatal(server)
		}
	}
	if internalImageServer("https://jira.example", netguard.ErrPrivateAddress) != "" {
		t.Fatal("служебный адрес предложен пользователю")
	}
}
