package netguard

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestImageServer(t *testing.T) {
	for _, raw := range []string{"http://jira.example/logo", "https://jira.example:8443/logo", "https://user:pw@jira.example/a", "https://127.0.0.1/", "https://192.168.4.4/", "https://[fd00::1]/", "https://x.localhost/", "https://printer.local/", "https://host/", "https://jira..example/", "https://jira.example./", "https://host.example:/", "https://a_b.example/", "https://jira.рф/"} {
		u, _ := url.Parse(raw)
		if ImageServer(u) != "" {
			t.Errorf("предложен %q", raw)
		}
	}
	u, _ := url.Parse("https://JIRA.EXAMPLE:443/logo?token=redacted")
	if name := ImageServer(u); name != "jira.example" {
		t.Fatal(name)
	}
}

func TestImageConnectionBoundToServer(t *testing.T) {
	for _, tc := range []struct {
		addr, ip string
		allow    bool
	}{
		{"jira.example:443", "10.1.2.3", true}, {"jira.example:443", "172.16.0.42", true}, {"jira.example:443", "192.168.4.4", true}, {"jira.example:443", "fd00::f", true},
		{"jira.example:80", "10.1.2.3", false}, {"other.example:443", "10.1.2.3", false}, {"jira.example:443", "127.0.0.1", false}, {"jira.example:443", "::1", false}, {"jira.example:443", "169.254.169.254", false}, {"jira.example:443", "fe80::17", false}, {"jira.example:443", "100.100.100.200", false}, {"jira.example:443", "8.8.8.8", false}, {"jira.example:443", "::ffff:127.0.0.1", false}, {"jira.example:443", "64:ff9b::a00:1", false},
	} {
		resolver := &fakeResolver{ips: []netip.Addr{netip.MustParseAddr(tc.ip)}}
		called := false
		_, _ = imageDial("jira.example", resolver, func(_ context.Context, _, a string) (net.Conn, error) {
			called = true
			if a != net.JoinHostPort(tc.ip, "443") {
				t.Fatal(a)
			}
			return nil, nil
		})(context.Background(), "tcp", tc.addr)
		if called != tc.allow || resolver.calls > 1 {
			t.Errorf("%+v dial=%t calls=%d", tc, called, resolver.calls)
		}
	}
}
func TestImageNoMixedDNSOrRedirect(t *testing.T) {
	for _, extra := range []string{"8.8.8.8", "169.254.169.254", "127.0.0.1", ""} {
		ips := []netip.Addr{netip.MustParseAddr("10.0.0.2")}
		if extra != "" {
			ips = append(ips, netip.MustParseAddr(extra))
		}
		r := &fakeResolver{ips: ips}
		noDial := func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("небезопасное соединение")
			return nil, nil
		}
		_, err := publicDial(r, noDial)(context.Background(), "tcp", "jira.example:443")
		if !errors.Is(err, ErrPrivateAddress) || errors.Is(err, ErrPrivateNetwork) != (extra == "") {
			t.Fatal(extra, err)
		}
		if extra != "" {
			_, _ = imageDial("jira.example", r, noDial)(context.Background(), "tcp", "jira.example:443")
		}
	}
	client := PrivateImageClient("jira.example")
	tr := client.Transport.(imageTransport).transport
	if tr.Proxy != nil || tr.TLSClientConfig != nil || client.Jar != nil || client.CheckRedirect(nil, nil) == nil || client.Timeout == 0 {
		t.Fatal("небезопасная конфигурация")
	}
	for _, addr := range []string{"https://other.example/logo", "http://jira.example/logo", "https://jira.example:8000/logo"} {
		req, _ := http.NewRequest("GET", addr, nil)
		if _, err := client.Do(req); !errors.Is(err, ErrPrivateAddress) {
			t.Error(addr, err)
		}
	}
}

// Локальный TLS-стенд заменяет только соединение TCP.
// Реальная проверка имени и доверия к издателю остаётся в net/http.
func TestPrivateImageTLS(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://example.com/image", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	for _, tc := range []struct {
		name, path string
		trust, ok  bool
	}{
		{"example.com", "/image", false, false}, {"other.invalid", "/image", true, false},
		{"example.com", "/image", true, true}, {"example.com", "/redirect", true, false},
	} {
		client := PrivateImageClient(tc.name)
		tr := client.Transport.(imageTransport).transport
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		if tc.trust {
			tr.TLSClientConfig = &tls.Config{RootCAs: roots}
		}
		r, err := client.Get("https://" + tc.name + tc.path)
		if r != nil {
			r.Body.Close()
		}
		if (err == nil) != tc.ok {
			t.Errorf("%+v %v", tc, err)
		}
	}
	if count.Load() != 2 {
		t.Fatal(count.Load())
	}
}
