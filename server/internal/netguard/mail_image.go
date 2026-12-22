package netguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrPrivateNetwork отличает однородный ответ RFC 1918/ULA от адресов
// служебных интерфейсов. Обычный клиент по-прежнему блокирует оба случая.
var ErrPrivateNetwork = fmt.Errorf("частная сеть: %w", ErrPrivateAddress)

func privateNetwork(ips []netip.Addr) bool {
	if len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if ip.Zone() != "" || !ip.Unmap().IsPrivate() {
			return false
		}
	}
	return true
}

var imageDNSLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// ImageServer возвращает только имя, которое можно показать целиком
// при подтверждении. IP-литералы и нестандартные порты не предлагаются.
func ImageServer(u *url.URL) string {
	if ValidateURL(u) != nil || u.Scheme != "https" || u.Opaque != "" {
		return ""
	}
	name := strings.ToLower(u.Hostname())
	host := strings.ToLower(u.Host)
	if len(name) > 253 || !strings.Contains(name, ".") || (host != name && host != name+":443") {
		return ""
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return ""
	}
	for _, s := range strings.Split(name, ".") {
		if !imageDNSLabel.MatchString(s) {
			return ""
		}
	}
	return name
}

// В отличие от обычного клиента, разрешение на одну загрузку не даёт
// права сменить узел, порт или перейти из частной сети в публичную.
func imageDial(name string, resolve resolver, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || !strings.EqualFold(host, name) || name == "" {
			return nil, ErrPrivateAddress
		}
		ips, err := resolve.LookupNetIP(ctx, "ip", name)
		if err != nil {
			return nil, err
		}
		if !privateNetwork(ips) {
			return nil, ErrPrivateAddress
		}
		for _, ip := range ips {
			var conn net.Conn
			conn, err = dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, err
	}
}

type imageTransport struct {
	name      string
	transport *http.Transport
}

func (t imageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || t.name == "" || ImageServer(req.URL) != t.name || req.Host != "" && req.Host != req.URL.Host {
		return nil, ErrPrivateAddress
	}
	return t.transport.RoundTrip(req)
}

// PrivateImageClient создаётся только для выбора одного узла в письме.
// TLS использует системную проверку имени и цепочки сертификатов.
func PrivateImageClient(name string) *http.Client {
	t := &http.Transport{
		DialContext:       imageDial(name, net.DefaultResolver, (&net.Dialer{Timeout: 5 * time.Second}).DialContext),
		DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: imageTransport{name, t}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return fmt.Errorf("перенаправление картинки запрещено")
	}}
}
