package api

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/netguard"
)

func TestDeskPictureRedirectRetry(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	var urls []string
	cached := map[string]string{}
	for i := range 7 {
		addr := fmt.Sprintf("http://mail.example/%d?auth=private", i)
		urls = append(urls, addr)
		if i < 3 {
			cached["remote:"+addr] = "already downloaded"
		}
	}
	var loaded atomic.Int32
	client := &http.Client{CheckRedirect: deskPictureRedirect, Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path < "/3" {
			t.Error("redownloaded cached image")
		}
		if r.Referer() != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Accept") != deskPictureAccept {
			t.Error("unexpected headers")
		}
		var location string
		switch {
		case r.URL.Scheme == "http":
			location = "https://mail.example" + r.URL.Path
		case r.URL.Host == "mail.example":
			location = "https://cdn.example" + r.URL.Path
		default:
			loaded.Add(1)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b.Bytes()))}, nil
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {location}}, Body: http.NoBody}, nil
	})}
	pics, issues := fetchDeskImages(client, urls, cached, 5000)
	if len(pics) != 7 || loaded.Load() != 4 || len(issues) > 0 {
		t.Fatal(len(pics), loaded.Load(), issues.message())
	}
	for _, addr := range urls {
		if pics["remote:"+addr] == "" {
			t.Error("image not bound to original address")
		}
	}
}

func TestDeskPictureRejectUnsafeRedirects(t *testing.T) {
	for _, target := range []string{"http://cdn.example/x", "https://127.0.0.1/x", "https://[::1]/x", "https://u:pass@cdn.example/x", "https://host.local/x", "https://cdn.example:8443/x", "https://img.example/start", "https://dns.example/x"} {
		calls := 0
		client := &http.Client{CheckRedirect: deskPictureRedirect, Transport: imageTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host == "dns.example" {
				return nil, netguard.ErrPrivateNetwork
			}
			if calls > 1 {
				t.Fatal("unsafe request", target)
			}
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {target}}, Body: http.NoBody}, nil
		})}
		_, reason, server := deskImageGet(context.Background(), client, "https://img.example/start")
		if reason == "" || server != "" || strings.Contains(reason, "example") {
			t.Error(target, reason, server)
		}
	}
}
