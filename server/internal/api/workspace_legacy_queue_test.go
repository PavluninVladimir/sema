package api

import (
	"net/url"
	"testing"
)

// T42 проверяет прежнюю настройку очереди, а не все маршруты моделей.
// В обычном интерфейсе смену разрешает только собственный пропуск установки.
func TestWorkspaceLegacyCloudQueue(t *testing.T) {
	n, r, space := wsSearchNode(t)
	if err := n.eng.SetCloudHelp(false); err != nil {
		t.Fatal(err)
	}
	sdCheck(t, n.st.SetSetting("future.fixture.revision", "keep"))
	req := url.Values{"action": {"set_queue_limits"}, "screen": {"queue"}, "cloud_after": {"5"}}
	body := `{"action":"set_queue_limits","screen":"queue","params":{"cloud_after":"5"}}`
	member := wsIssue(t, r, space, `{"account":"alex","role":"admin"}`)
	for _, token := range []string{member, r.Owner} {
		r.request(t, token, "/do", false, req, 403)
		wsRequest(t, n.URL, token, "POST", "/api/action", body, 403)
	}
	wsRequest(t, n.URL, r.Owner, "PUT", wsRoot+space+"/settings", `{"schema":1,"scope":"instance","changes":[{"key":"queue.cloud_help","value":"1","expected":0}]}`, 400)
	if n.eng.CloudHelpOn() || n.st.Setting("future.fixture.revision", "") != "keep" {
		t.Fatal("устаревшая форма сняла запрет или перезаписала неизвестную настройку")
	}
	// Контроль проверяет, что команда действительно включает резерв.
	r.request(t, n.Token, "/do", false, req, 200)
	if !n.eng.CloudHelpOn() || n.eng.CloudHelpAfter() != 5 || n.st.Setting("future.fixture.revision", "") != "keep" {
		t.Fatal("не воспроизведено действие старой формы")
	}
}
