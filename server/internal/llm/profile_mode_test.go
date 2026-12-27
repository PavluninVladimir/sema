package llm

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProtectedModelTransportStopsRedirect(t *testing.T) {
	var received atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()
	var marked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		marked.Store(r.Header.Get(LocalModelOnlyHeader) != "")
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	var proxyChecks atomic.Int32
	transport := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		proxyChecks.Add(1)
		return nil, nil
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, restricted := range []bool{true, false} {
		ctx := WithLocalModels(t.Context(), func() bool { return restricted })
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("выдуманный документ"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := DoModelRequest(client, req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if restricted && (resp.StatusCode != http.StatusTemporaryRedirect || received.Load() != 0 || !marked.Load() || proxyChecks.Load() != 0) {
			t.Fatalf("редирект переслал тело: HTTP %d, запросов %d", resp.StatusCode, received.Load())
		}
		if !restricted && (resp.StatusCode != http.StatusOK || received.Load() != 1 || marked.Load() || proxyChecks.Load() != 2) {
			t.Fatalf("обычный транспорт изменился: HTTP %d, запросов %d", resp.StatusCode, received.Load())
		}
	}
}

func TestProtectedModelTransportStopsRedirectAfterModeChange(t *testing.T) {
	var restricted atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("после смены режима передано тело при редиректе")
	}))
	defer destination.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		restricted.Store(true)
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	ctx := WithLocalModels(t.Context(), restricted.Load)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("выдуманный документ"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := DoModelRequest(http.DefaultClient, req)
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrLocalModelsOnly) {
		t.Fatalf("ожидали отказ защищённого режима: %v", err)
	}
}

func TestLoopbackModelURL(t *testing.T) {
	for addr, want := range map[string]bool{
		"http://localhost:1234/v1":     true,
		"http://127.0.0.2:1234/v1":     true,
		"https://[::1]:1234/v1":        true,
		"http://192.168.1.3:1234/v1":   false,
		"http://host.docker.internal":  false,
		"http://embedding:8080/v1":     false,
		"http://localhost.example.com": false,
		"http://localhost@example.com": false,
	} {
		if got := LoopbackModelURL(addr); got != want {
			t.Errorf("%s: %v, ожидалось %v", addr, got, want)
		}
	}
}
