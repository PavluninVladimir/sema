package api

import (
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"strings"
	"testing"
)

func TestWorkspaceManagedFormConsent(t *testing.T) {
	n, _, _ := wsSearchNode(t)
	noConsent := "{\"action\":\"assign_managed\",\"screen\":\"tasks\",\"target\":\"command\",\"params\":{\"goal\":\"демо\"}}"
	msg := wsRequest(t, n.URL, n.Token, "POST", "/api/action", noConsent, 500)
	if !strings.Contains(msg, "подтвердите передачу") {
		t.Fatal("нет явного согласия")
	}
	wsRequest(t, n.URL, n.Owner, "POST", "/api/action", noConsent, 403)
}

func TestWorkspaceManagedFormRetry(t *testing.T) {
	form := managedForm([]engine.ManagedProfile{{Key: "a"}, {Key: "b"}})
	cs := []Component{{Children: []Component{form}}}
	req := actionRequest{Action: "assign_managed", Target: "request-a", Params: map[string]string{"budget": "3", "build": "v4", "goal": "Обзор", "checks": "ПК\nТелефон", "profile": "b", "consent": "true"}}
	restoreManagedForm(cs, req)
	got := cs[0].Children[0]
	if got.Submit.Target != req.Target || !got.Fields[0].ShowSelection || got.Fields[0].Value != "b" || got.Fields[3].Value != "v4" || got.Fields[4].Value != "3" || got.Fields[1].Value != "Обзор" || got.Fields[2].Value != "ПК\nТелефон" || got.Fields[len(got.Fields)-1].Name != "consent" || got.Fields[len(got.Fields)-1].Value != "" {
		t.Fatal("изменилось поручение или восстановилось согласие")
	}
}
