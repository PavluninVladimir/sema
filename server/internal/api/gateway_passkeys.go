package api

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"golang.org/x/net/publicsuffix"
)

var gatewayHostDef = store.Careful(store.DefText("agents.gateway_host", ""))

func validGatewayHost(host string) bool {
	if len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(host); err != nil {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func (s *Server) gatewayHost() string {
	h := s.eng.Store().SettingText(gatewayHostDef)
	if h == "" || !validGatewayHost(h) || strings.EqualFold(h, s.auth.RPID()) || s.eng.GatewayAddr() == "" {
		return ""
	}
	g, ok := s.eng.GatewayAgent()
	if !ok || g.State != store.AgentOK || !slices.Contains(g.Allowed, engine.CanGateway) || !slices.Contains(g.Can, engine.CanGateway) {
		return ""
	}
	return h
}

func (s *Server) checkGatewayHost(h string) error {
	if h == "" {
		return nil
	}
	if !validGatewayHost(h) || strings.EqualFold(h, s.auth.RPID()) {
		return fmt.Errorf("укажите отдельный домен без https://, порта и пути")
	}
	if g, ok := s.eng.GatewayAgent(); !ok || g.State != store.AgentOK {
		return fmt.Errorf("сначала подключите агента с ролью «Шлюз»")
	}
	return nil
}

// Host выбирает только заранее заданный адрес. Заголовки прокси не задают RP.
func (s *Server) passkeySite(r *http.Request) auth.PasskeySite {
	if h := s.gatewayHost(); h != "" && (strings.EqualFold(r.Host, h) || strings.EqualFold(r.Host, h+":443")) {
		return s.auth.GatewaySite(h)
	}
	return s.auth.LocalSite()
}
