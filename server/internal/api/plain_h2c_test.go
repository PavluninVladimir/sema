package api

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
)

// Обычный порт отвечает и HTTP/1, и HTTP/2 без шифрования, и второй держит
// одно соединение на много запросов: так шлюз перестаёт звонить Сёме на
// каждый запрос (решение 10 изменения agent-gateway).
func TestPlainPortSpeaksH2C(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := plainServer("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	}))
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	url := "http://" + ln.Addr().String() + "/api/health"

	get := func(c *http.Client) string {
		t.Helper()
		resp, err := c.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if got := get(&http.Client{}); got != "HTTP/1.1" {
		t.Fatalf("клиент HTTP/1 получил %q", got)
	}

	var mu sync.Mutex
	dials := 0
	h2 := new(http.Protocols)
	h2.SetUnencryptedHTTP2(true)
	c := &http.Client{Transport: &http.Transport{Protocols: h2,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			dials++
			mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}}}
	// соединение прогрето — так у шлюза: он открывает его до первого
	// запроса браузера. На холодном транспорте одновременные запросы
	// дозваниваются каждый сам
	if got := get(c); got != "HTTP/2.0" {
		t.Fatalf("h2c получил %q", got)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := get(c); got != "HTTP/2.0" {
				t.Errorf("h2c получил %q", got)
			}
		}()
	}
	wg.Wait()
	if dials != 1 {
		t.Fatalf("девять запросов h2c открыли %d соединений, а не одно", dials)
	}
}
