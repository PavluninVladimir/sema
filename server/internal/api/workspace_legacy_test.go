package api

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// Старые документы отдают и меню со счётчиками, и подсказки, и историю.
// Пропуск пространства открывает только узкие проекции. Проверяем после
// прогрева настоящими документами с полными правами, включая HTML и телефон.
func TestWorkspaceSearchLegacyDocuments(t *testing.T) {
	n, r, space := wsSearchNode(t)
	key := wsIssue(t, r, space, fmt.Sprintf(`{"account":"alex","role":"reviewer","facts":[{"fact":%d,"action":"search","effect":"allow"}]}`, n.FactID))
	doc := fmt.Sprintf("memory:rec:%d", n.FactID)
	for _, view := range []struct {
		prefix string
		phone  bool
	}{{"/api/ui", false}, {"/api/ui", true}, {"/ui", false}} {
		for _, screen := range []string{doc, "memory@project", "memory~areas", "memory:graph", "memory:log", "memory:sessions", "files", "notifications"} {
			p := view.prefix + "?screen=" + url.QueryEscape(screen)
			if screen == "files" {
				p += "&search=" + url.QueryEscape(n.Marker)
			}
			original := r.request(t, n.Token, p, view.phone, nil, 200)
			if screen == doc && !strings.Contains(original, n.Marker) {
				t.Fatalf("нет контрольной записи %s, телефон=%v", p, view.phone)
			}
			denied := r.request(t, key, p, view.phone, nil, 403)
			miss := r.request(t, key, view.prefix+"?screen=memory%3Arec%3A9999999", view.phone, nil, 403)
			if strings.Contains(denied, n.Marker) || denied != miss {
				t.Fatalf("содержимое или наличие объекта видно через отказ %s", p)
			}
		}
	}
	for _, p := range []string{"/api/ws", "/api/push/key"} {
		r.request(t, key, p, false, nil, 403)
	}
	// Не принимаем кэш прежней роли при автоматическом повторе.
	wsRequest(t, n.URL, r.Owner, "POST", wsRoot+space+"/revoke", `{"account":"alex"}`, 204)
	r.request(t, key, "/api/ui?screen="+url.QueryEscape(doc), false, nil, 401)
}
