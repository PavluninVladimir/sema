package api

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Адрес возвращает сам выбранный узел через авторизованный канал профиля.
// Этот внутренний запрос не публикуется в HTTP-маршрутизаторе.
const profileOriginPath = "/profile/settings-origin"

func settingsLink(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || len(origin) > 512 || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip := net.ParseIP(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
		return ""
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (ip.IsPrivate() || strings.HasSuffix(host, ".local"))) {
		return ""
	}
	u.Path = "/"
	u.Fragment = "screen=settings"
	return u.String()
}

func (s *Server) remoteSettings(ctx context.Context, doc *Document, peer string) {
	doc.Heading = "Настройки"
	doc.Subheading = "Управление этим профилем передано на сервер."
	doc.Searchable = false
	doc.ToolbarActions = nil
	doc.Panel = nil
	doc.Tabs = nil
	row := Component{Type: "row", Subtitle: "Все задачи выполняются на сервере Сёмы", Caption: "Настройки профиля меняются только на сервере. На этом Mac задачи профиля не запускаются."}
	link := ""
	if peer != "" && s.eng.RemoteProfilePeer() == peer {
		ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		defer cancel()
		raw, _ := packProfileHTTP(profileHTTPRequest{Method: http.MethodGet, URI: profileOriginPath}, nil)
		if answer, err := s.eng.RequestProfileHTTP(ctx, peer, raw); err == nil && s.eng.RemoteProfilePeer() == peer {
			var res profileHTTPResponse
			if body, err := unpackProfileHTTP(answer, &res); err == nil && res.Status == 200 {
				link = settingsLink(string(body))
			}
		}
	}
	if link != "" {
		row.Actions = []Action{{Action: "$open", Label: "Открыть настройки на сервере", Target: link, Style: "primary"}}
		row.Meta = link
	} else if s.eng.RemoteProfilePeer() == "" {
		row.Caption += " Сейчас нет связи с сервером."
	} else {
		row.Caption += " Сервер не сообщил адрес для браузера. Проверьте адрес входа и версию сервера."
	}
	doc.Components = []Component{{Type: "section", Title: "Управление профилем", Children: []Component{row}}}
	if link != "" {
		doc.Components = append(doc.Components, Component{Type: "section", Title: "Перенос настроек Pi", Children: []Component{{Type: "row", Subtitle: "Провайдеры и модели с этого Mac", Caption: "Вставьте список в разделе «Pi и Codex» на сервере. Ключи и данные входа останутся на Mac.", Actions: []Action{{Action: "$pi_catalog", Label: "Скопировать настройки Pi", Confirm: "Скопировать в буфер обмена названия моделей и адреса провайдеров без ключей?", ConfirmOK: "Скопировать"}}}}})
	}
}
