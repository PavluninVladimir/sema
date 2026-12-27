package llm

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrLocalModelsOnly = errors.New("профиль разрешает только модели и эмбеддеры на этом устройстве")

// LocalModelOnlyHeader сообщает HTTP-адаптеру о запрете передачи дальше.
const LocalModelOnlyHeader = "X-Sema-Local-Model"

// CodexBridgePort и CodexBridgeModel распознают штатные настройки моста
// даже у версии, которая ещё не знает заголовок LocalModelOnlyHeader.
const (
	CodexBridgePort  = "8791"
	CodexBridgeModel = "codex"
)

// LoopbackModelURL проверяет фактический HTTP-адрес модели. Домашняя сеть,
// соседний контейнер и адрес хозяина из контейнера под это правило не подпадают.
func LoopbackModelURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.User == nil && !u.ForceQuery && u.RawQuery == "" && u.Fragment == "" && loopbackHost(u.Hostname())
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()
}

// ProviderOnLoopback смотрит на адрес самого провайдера после подстановок.
// CLI нельзя проверить по адресу сокета, поэтому он сюда не входит.
func ProviderOnLoopback(p Provider) bool {
	switch p := p.(type) {
	case *openAI:
		if !LoopbackModelURL(p.baseURL) {
			return false
		}
		u, _ := url.Parse(p.baseURL)
		return u.Port() != CodexBridgePort && !strings.EqualFold(p.model, CodexBridgeModel)
	case *anthropic:
		return LoopbackModelURL(p.baseURL)
	case *perplexity:
		return LoopbackModelURL(p.baseURL)
	default:
		return false
	}
}

type localModelsKey struct{}

// WithLocalModels сохраняет ограничение до конца вызова и позволяет
// проверить новое значение режима непосредственно перед отправкой.
func WithLocalModels(ctx context.Context, restricted func() bool) context.Context {
	prev, _ := ctx.Value(localModelsKey{}).(func() bool)
	if LocalModelsOnly(ctx) || restricted() {
		restricted = func() bool { return true }
	} else if prev != nil {
		current := restricted
		restricted = func() bool { return prev() || current() }
	}
	return context.WithValue(ctx, localModelsKey{}, restricted)
}

func LocalModelsOnly(ctx context.Context) bool {
	restricted, _ := ctx.Value(localModelsKey{}).(func() bool)
	return restricted != nil && restricted()
}

var loopbackModelTransport = &http.Transport{
	DialContext:         dialLoopbackModel,
	TLSHandshakeTimeout: 10 * time.Second,
	IdleConnTimeout:     90 * time.Second,
}

func dialLoopbackModel(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !loopbackHost(host) {
		return nil, ErrLocalModelsOnly
	}
	dialer := net.Dialer{Timeout: 30 * time.Second}
	if strings.EqualFold(host, "localhost") {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		if err == nil {
			return conn, nil
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort("::1", port))
	}
	return dialer.DialContext(ctx, network, addr)
}

type normalModelTransport struct {
	http.RoundTripper
}

func (t normalModelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Редирект старого запроса тоже отправляет данные. Проверяем каждую
	// отправку, если владелец сменил режим уже после первого обращения.
	if LocalModelsOnly(req.Context()) {
		return nil, ErrLocalModelsOnly
	}
	return t.RoundTripper.RoundTrip(req)
}

// DoModelRequest отправляет локальный запрос напрямую, без прокси и редиректов.
// Под локальным адресом не может скрыться имя, которое разрешается через DNS.
func DoModelRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	if !LocalModelsOnly(req.Context()) {
		if req.Context().Value(localModelsKey{}) == nil {
			return client.Do(req)
		}
		normal := *client
		transport := normal.Transport
		if transport == nil {
			transport = http.DefaultTransport
		}
		normal.Transport = normalModelTransport{transport}
		return normal.Do(req)
	}
	if !LoopbackModelURL(req.URL.String()) || WebSearchOf(req.Context()) {
		return nil, ErrLocalModelsOnly
	}
	local := http.Client{
		Transport: loopbackModelTransport,
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	localReq := req.Clone(req.Context())
	if localReq.Header == nil {
		localReq.Header = make(http.Header)
	}
	localReq.Header.Set(LocalModelOnlyHeader, "1")
	return local.Do(localReq)
}
