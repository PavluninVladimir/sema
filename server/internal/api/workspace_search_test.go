package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/embed"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func wsHits(t *testing.T, server, token, path, body string, want ...store.WorkspaceHit) {
	t.Helper()
	raw := wsRequest(t, server, token, "POST", path, body, 200)
	if want == nil {
		want = []store.WorkspaceHit{}
	}
	expected, err := json.Marshal(want)
	sdCheck(t, err)
	if strings.TrimSpace(raw) != string(expected) {
		t.Fatalf("ответ поиска отличается от разрешённой проекции %s, длина %d", expected, len(raw))
	}
}

func TestWorkspaceSearchColdAndWarm(t *testing.T) {
	nodes := sdStart(t, sdRead(t))
	a, b := nodes["A"], nodes["B"]
	accounts := map[string]string{}
	paths := map[string]string{}
	for _, n := range []*sdRemote{a, b} {
		m := wsIdentity(t, n, n.Owner)
		paths[n.ID] = wsRoot + m.Workspace + "/search"
		accounts[n.ID] = wsIssue(t, n, m.Workspace, fmt.Sprintf(`{"account":"alex","role":"reviewer","rules":[{"file":%d,"action":"search","effect":"allow"}],"facts":[{"fact":%d,"action":"search","effect":"allow"}]}`, n.FileID, n.FactID))
	}
	for _, n := range []*sdRemote{b, a, b, a} {
		other := b
		if n == b {
			other = a
		}
		key, url := accounts[n.ID], paths[n.ID]
		wsHits(t, n.URL, key, url, fmt.Sprintf(`{"query":%q}`, n.Marker), store.WorkspaceHit{Fact: n.FactID}, store.WorkspaceHit{File: n.FileID})
		wsHits(t, n.URL, key, url, fmt.Sprintf(`{"query":%q}`, other.Marker))
		wsHits(t, n.URL, key, url, `{"query":"%"}`)
		wsRequest(t, n.URL, key, "GET", strings.TrimSuffix(url, "search")+fmt.Sprintf("files/%d", n.FileID), "", 403)
	}
	wsRequest(t, a.URL, accounts["A"], "POST", paths["B"], `{"query":"x"}`, 403)
	wsRequest(t, a.URL, accounts["A"], "POST", paths["A"], `{"query":"  "}`, 400)
}

func wsSearchNode(t *testing.T) (*sdNode, *sdRemote, string) {
	t.Helper()
	c := sdRead(t)
	n := sdLocal(t, c, c.Spaces[0])
	sdCheck(t, n.st.InitWorkspaceOwner(func(v string) error { n.Owner = v; return nil }))
	remote := &sdRemote{sdSpace: n.sdSpace, sdEndpoint: n.sdEndpoint}
	return n, remote, wsIdentity(t, remote, n.Owner).Workspace
}

func TestWorkspaceSearchVectorsGraphAndRevocation(t *testing.T) {
	n, r, space := wsSearchNode(t)
	m, err := n.st.MemoryByID(n.FactID)
	sdCheck(t, err)
	add := func(text string) int64 {
		id, err := n.st.SaveMemory(&store.Memory{Kind: store.MemFact, Area: m.Area, Text: text, Agent: "local"})
		sdCheck(t, err)
		return id
	}
	second := add("второй доступный факт")
	hidden := add("закрытый сосед")
	node := func(name string) int64 {
		id, err := n.st.EnsureMemoryNode("project", name, m.Area)
		sdCheck(t, err)
		return id
	}
	parent := node("не выдавать имя узла")
	for _, id := range []int64{n.FactID, second, hidden} {
		sdCheck(t, n.st.AddMemoryEdge(parent, node(fmt.Sprintf("узел %d", id)), "связан", id))
	}
	sdCheck(t, n.st.SaveMemoryVector(n.FactID, embed.EncodeVec([]float32{1, 0})))
	sdCheck(t, n.st.SaveMemoryVector(second, embed.EncodeVec([]float32{0, 1})))
	sdCheck(t, n.st.SaveMemoryVector(hidden, embed.EncodeVec([]float32{1, 0})))
	grant := func(account string, ids ...int64) string {
		g := store.WorkspaceGrant{Account: account, Role: "reviewer"}
		for _, id := range ids {
			g.Facts = append(g.Facts, workspace.FactRule{Fact: id, Action: "search", Effect: "allow"}, workspace.FactRule{Fact: id, Action: "compare", Effect: "allow"})
		}
		body, err := json.Marshal(g)
		sdCheck(t, err)
		return wsIssue(t, r, space, string(body))
	}
	a, b := grant("alex", n.FactID, second), grant("visitor", hidden)
	base := wsRoot + space + "/"
	search := base + "search"
	hit := func(id int64) store.WorkspaceHit { return store.WorkspaceHit{Fact: id} }
	sim := `{"vector":[1,0]}`
	related := func(id int64) string { return fmt.Sprintf(`{"related":%d}`, id) }
	wsHits(t, n.URL, b, search, sim, hit(hidden))
	wsHits(t, n.URL, a, search, sim, hit(n.FactID))
	wsHits(t, n.URL, a, search, `{"query":"закрытый сосед"}`)
	wsHits(t, n.URL, a, search, related(n.FactID), hit(second))
	wsHits(t, n.URL, a, search, related(second), hit(n.FactID))
	wsHits(t, n.URL, a, search, related(hidden))
	wsHits(t, n.URL, b, search, related(n.FactID))
	wsRequest(t, n.URL, r.Owner, "PUT", base+"blocks", `{"actions":["compare"]}`, 204)
	wsHits(t, n.URL, a, search, related(n.FactID))
	wsRequest(t, n.URL, r.Owner, "PUT", base+"blocks", `{"actions":["search"]}`, 204)
	wsHits(t, n.URL, a, search, sim)
	wsRequest(t, n.URL, r.Owner, "PUT", base+"blocks", `{"actions":[]}`, 204)
	m.Text = "обновлённая версия"
	sdCheck(t, n.st.UpdateMemory(m))
	wsHits(t, n.URL, a, search, sim)
	wsHits(t, n.URL, a, search, `{"query":"обновлённая версия"}`)
	wsHits(t, n.URL, a, search, related(second))
	wsHits(t, n.URL, b, search, sim, hit(hidden))
	_ = grant("visitor")
	wsRequest(t, n.URL, b, "POST", search, sim, 401)
}
