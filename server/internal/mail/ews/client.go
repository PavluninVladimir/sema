// Package ews — почта Exchange своего сервера по EWS (SOAP поверх HTTPS).
//
// Почтовая часть Сёмы говорит на IMAP, а корпоративный Exchange обычно
// отдаёт почту только по EWS. Пакет даёт два слоя: клиента EWS (этот файл
// и ops.go) и переходник (gateway.go) — сервер IMAP в процессе, который на
// каждую команду спрашивает Exchange. Почтовые воркеры переходника не видят:
// для них это ещё один ящик IMAP.
//
// Транспорт взят из проекта two-way-sync-calendar, где он проверен на живом
// Exchange: NTLM держится только на HTTP/1.1 и одном соединении на сервер.
package ews

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Azure/go-ntlmssp"
)

// Способы входа.
const (
	AuthNTLM  = "ntlm"
	AuthBasic = "basic"
)

// DefaultVersion — версия схемы EWS в заголовке запроса. Exchange 2013 и
// новее; на ней работает и календарь в two-way-sync-calendar.
const DefaultVersion = "Exchange2013"

// DefaultTimeout — предел одного запроса, если в Config не задан свой.
const DefaultTimeout = 60 * time.Second

// Config — куда и как входить. Пароль приходит из хранилища секретов и
// никуда отсюда не пишется: ни в ошибки, ни в журнал.
type Config struct {
	URL           string // https://<сервер>/EWS/Exchange.asmx
	Login         string // DOMAIN\user или user@domain
	Password      string
	Auth          string // ntlm (по умолчанию) | basic
	CAFile        string // PEM корневого сертификата для самоподписанного сервера
	Timeout       time.Duration
	Version       string
	BeforeRequest func() error // Проверка допуска перед каждым запросом.
}

// ErrLoginRefused — сервер отверг логин или пароль (HTTP 401). После него
// клиент с теми же данными в сеть не ходит: каждая попытка со старым
// паролем — ещё одна неудача входа в домене, и учётку блокирует за час.
var ErrLoginRefused = errors.New("Exchange отклонил логин или пароль")

// ErrForbidden — вход прошёл, но EWS для этой учётки закрыт (HTTP 403):
// это решение администратора, а не неверный пароль.
var ErrForbidden = errors.New("Exchange закрыл EWS для этой учётки")

// ResponseError — ошибка из ответа EWS: код и текст сервера.
type ResponseError struct {
	Code string
	Text string
}

func (e *ResponseError) Error() string {
	switch {
	case e.Code != "" && e.Text != "":
		return "Exchange: " + e.Code + ": " + e.Text
	case e.Code != "":
		return "Exchange: " + e.Code
	}
	return "Exchange: " + e.Text
}

// IsCode — ошибка EWS с этим кодом.
func IsCode(err error, code string) bool {
	var re *ResponseError
	return errors.As(err, &re) && re.Code == code
}

// refused — отпечатки данных входа, которые сервер уже отверг в этом
// процессе. Движок хранит то же в базе (переживает перезапуск), а это —
// последняя линия: даже чужой путь в пакет не сделает вторую попытку.
var refused sync.Map

// Fingerprint — отпечаток данных входа: адрес, логин и пароль. Сам пароль
// по отпечатку не восстановить, а смена любого из трёх даёт новый.
func Fingerprint(rawURL, login, password string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(rawURL) + "\x00" + strings.ToLower(strings.TrimSpace(login)) + "\x00" + password))
	return hex.EncodeToString(h[:8])
}

// Forget снимает отметку об отказе: человек сам попросил попробовать.
func Forget(fp string) { refused.Delete(fp) }

// Client — запросы к одному серверу EWS.
type Client struct {
	cfg  Config
	http *http.Client
	fp   string
}

// NewClient проверяет настройки и собирает клиента. В сеть не ходит.
func NewClient(cfg Config) (*Client, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Auth == "" {
		cfg.Auth = AuthNTLM
	}
	if cfg.Version == "" {
		cfg.Version = DefaultVersion
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	hc, err := newHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{cfg: cfg, http: hc, fp: Fingerprint(cfg.URL, cfg.Login, cfg.Password)}, nil
}

// Fingerprint — отпечаток данных входа этого клиента.
func (c *Client) Fingerprint() string { return c.fp }

func (cfg Config) validate() error {
	u, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || u.Host == "" {
		return fmt.Errorf("адрес EWS не похож на адрес: %q — нужен вида https://<сервер>/EWS/Exchange.asmx", cfg.URL)
	}
	switch u.Scheme {
	case "https":
	case "http":
		// пароль по открытому каналу — только на этой же машине (тесты)
		if host := u.Hostname(); host != "localhost" && !isLoopback(host) {
			return fmt.Errorf("адрес EWS должен начинаться с https://: пароль по http ушёл бы открытым")
		}
	default:
		return fmt.Errorf("адрес EWS должен начинаться с https://")
	}
	if strings.TrimSpace(cfg.Login) == "" {
		return fmt.Errorf("не задан логин Exchange")
	}
	if cfg.Password == "" {
		return fmt.Errorf("не задан пароль Exchange")
	}
	switch cfg.Auth {
	case "", AuthNTLM, AuthBasic:
	default:
		return fmt.Errorf("способ входа %q неизвестен: ntlm или basic", cfg.Auth)
	}
	return nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// newHTTPClient собирает клиента под способ входа. Basic умеет стандартная
// библиотека; NTLM — рукопожатие в три запроса, его делает go-ntlmssp.
func newHTTPClient(cfg Config) (*http.Client, error) {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("корневой сертификат %s не читается: %w", cfg.CAFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("в файле %s нет сертификата PEM", cfg.CAFile)
		}
		base.TLSClientConfig.RootCAs = pool
	}
	var rt http.RoundTripper = base
	if cfg.Auth != AuthBasic {
		// NTLM авторизует TCP-соединение, а не запрос: сервер помнит
		// рукопожатие за соединением. HTTP/2 эту привязку ломает, и на
		// верный пароль приходит 401 — поэтому только HTTP/1.1 и одно
		// соединение на сервер, чтобы пул не подсунул другое посреди
		// рукопожатия.
		base.ForceAttemptHTTP2 = false
		base.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		base.TLSClientConfig.NextProtos = []string{"http/1.1"}
		base.MaxConnsPerHost = 1
		base.MaxIdleConnsPerHost = 1
		rt = ntlmssp.Negotiator{RoundTripper: base}
	}
	return &http.Client{Transport: rt, Timeout: cfg.Timeout}, nil
}

const soapHead = `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
<soap:Header><t:RequestServerVersion Version="`

// call отправляет тело запроса и разбирает ответ в out. Ошибку ответа
// сервера (ResponseClass="Error") возвращает первой: дальше разбирать нечего.
func (c *Client) post(ctx context.Context, body string) (*http.Response, error) {
	if c.cfg.BeforeRequest != nil {
		if err := c.cfg.BeforeRequest(); err != nil {
			return nil, err
		}
	}
	if _, ok := refused.Load(c.fp); ok {
		return nil, fmt.Errorf("%w — Сёма не пробует снова с теми же данными, пока их не поправят", ErrLoginRefused)
	}
	var buf bytes.Buffer
	buf.WriteString(soapHead)
	buf.WriteString(esc(c.cfg.Version))
	buf.WriteString(`"/></soap:Header><soap:Body>`)
	buf.WriteString(body)
	buf.WriteString(`</soap:Body></soap:Envelope>`)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, &buf)
	if err != nil {
		return nil, fmt.Errorf("запрос к Exchange не собрался: %w", err)
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	// go-ntlmssp берёт логин и пароль из этого же заголовка и подменяет
	// его своим рукопожатием; для Basic это и есть вход
	req.SetBasicAuth(c.cfg.Login, c.cfg.Password)

	transport := c.http
	if strings.HasPrefix(body, "<m:GetUserPhoto>") || strings.HasPrefix(body, "<m:ResolveNames ") {
		// A directory lookup is scoped to the configured mailbox endpoint.
		scoped := *c.http
		scoped.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		transport = &scoped
	}
	resp, err := transport.Do(req)
	if err != nil {
		return nil, transportError(c.cfg.URL, err)
	}
	return resp, nil
}

func (c *Client) call(ctx context.Context, body string, out *envelope) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	resp, err := c.post(ctx, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	limit := int64(512 << 20)
	if strings.HasPrefix(body, "<m:GetUserPhoto>") {
		limit = 768 << 10
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return fmt.Errorf("ответ Exchange оборвался: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		refused.Store(c.fp, time.Now())
		return fmt.Errorf("%w (HTTP 401). Для NTLM логин обычно пишется как ДОМЕН\\имя; проверьте его и пароль в OWA, прежде чем пробовать снова", ErrLoginRefused)
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w (HTTP 403)", ErrForbidden)
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusInternalServerError:
		// 500 у EWS — это SOAP Fault с кодом, разбираем как ответ
	default:
		return fmt.Errorf("Exchange ответил HTTP %d: %s", resp.StatusCode, clipText(payload, 200))
	}
	if err := xml.Unmarshal(payload, out); err != nil {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("Exchange ответил HTTP %d: %s", resp.StatusCode, clipText(payload, 200))
		}
		return fmt.Errorf("ответ Exchange не разобрался: %w", err)
	}
	if f := out.Body.Fault; f != nil {
		code := strings.TrimSpace(f.Detail.Code)
		text := strings.TrimSpace(f.String)
		if text == "" {
			text = strings.TrimSpace(f.Detail.Message)
		}
		return &ResponseError{Code: code, Text: text}
	}
	return nil
}

// transportError — сетевая ошибка понятными словами. Пароля в ней нет:
// он едет в заголовке, а заголовок в текст ошибки не попадает.
func transportError(endpoint string, err error) error {
	host := endpoint
	if u, perr := url.Parse(endpoint); perr == nil && u.Host != "" {
		host = u.Host
	}
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		return fmt.Errorf("адрес %s не найден: сервер Сёмы должен видеть Exchange из своей сети (корпоративный сервер часто открыт только из сети компании или через VPN): %w", host, err)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("Exchange %s не ответил вовремя: %w", host, err)
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("Exchange %s не ответил вовремя: %w", host, err)
	}
	return fmt.Errorf("Exchange %s недоступен: %w", host, err)
}

func clipText(b []byte, n int) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// esc — значение для текста и атрибута XML.
func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
