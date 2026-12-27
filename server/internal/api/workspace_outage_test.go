package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceNodeOutage(t *testing.T) {
	nodes := sdStart(t, sdRead(t))
	a := nodes["A"]
	if wsIdentity(t, a, a.Owner).Workspace == "" {
		t.Fatal("первый узел не готов")
	}
	keys := map[string]string{}
	prev := map[string]string{}
	for _, id := range []string{"L", "B"} {
		n := nodes[id]
		prev[id] = wsIdentity(t, n, n.Owner).Workspace
		keys[id] = wsIssue(t, n, prev[id], fmt.Sprintf(`{"account":"alex","role":"member","rules":[{"file":%d,"action":"view","effect":"allow"}]}`, n.FileID))
		if wsRequest(t, n.URL, keys[id], "GET", fmt.Sprintf("%s%s/files/%d", wsRoot, prev[id], n.FileID), "", 200) != "Вложение "+n.Marker {
			t.Fatal("неверное исходное вложение")
		}
	}
	a.shutdown()
	probe := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	if response, err := probe.Get(a.URL + wsRoot + "self"); err == nil {
		response.Body.Close()
		t.Fatal("узел А остался доступен")
	}
	for _, id := range []string{"L", "B"} {
		n := nodes[id]
		m := wsIdentity(t, n, n.Owner)
		if m.Workspace != prev[id] {
			t.Fatalf("сменился профиль %s", id)
		}
		file := fmt.Sprintf("%s%s/files/%d", wsRoot, m.Workspace, n.FileID)
		wsRequest(t, n.URL, n.Owner, "GET", file, "", 403)
		body := wsRequest(t, n.URL, keys[id], "GET", file, "", 200)
		if !strings.Contains(body, n.Marker) || strings.Contains(body, a.Marker) {
			t.Fatalf("выдано чужое содержимое %s", id)
		}
	}
}
