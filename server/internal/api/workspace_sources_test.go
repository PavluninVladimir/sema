package api

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWorkspaceSourcesAndVersions(t *testing.T) {
	n, r, space := wsSearchNode(t)
	base := wsRoot + space + "/sources"
	key := wsIssue(t, r, space, `{"account":"alex","role":"admin"}`)
	summary := store.WorkspaceRef{Kind: "summary", Key: strconv.FormatInt(n.FileID, 10)}
	fact := store.WorkspaceRef{Kind: "fact", Key: strconv.FormatInt(n.FactID, 10)}
	body := func(value any) string { b, err := json.Marshal(value); sdCheck(t, err); return string(b) }
	wsRequest(t, n.URL, key, "POST", base, body(fact), 403)
	sdCheck(t, n.st.MarkAttachment(n.FileID, "", "", 0, "", "Первая сводка"))
	inspect := func(ref store.WorkspaceRef) store.WorkspaceLineage {
		raw := wsRequest(t, n.URL, n.Owner, "POST", base, body(ref), 200)
		if strings.Contains(raw, n.Marker) || strings.Contains(raw, "сводка") {
			t.Fatal("журнал связей содержит данные")
		}
		var out store.WorkspaceLineage
		sdCheck(t, json.Unmarshal([]byte(raw), &out))
		return out
	}
	v1 := inspect(summary)
	if len(v1.Sources) != 1 || v1.Sources[0].Kind != "file" || v1.Sources[0].Version == "" {
		t.Fatal("нет версии вложения")
	}
	if d := inspect(v1.Sources[0]); len(d.Dependents) != 1 || d.Dependents[0] != v1.Resource {
		t.Fatal("нет обратной связи")
	}
	vFact := inspect(fact).Resource
	bind := func(result store.WorkspaceRef, status int, inputs ...store.WorkspaceRef) {
		wsRequest(t, n.URL, r.Owner, "POST", base+"/bind", body(map[string]any{"result": result, "sources": inputs}), status)
	}
	bind(vFact, 403, v1.Resource, store.WorkspaceRef{Kind: "file", Key: "42", Version: "missing"})
	if len(inspect(fact).Sources) != 0 {
		t.Fatal("частичная привязка после ошибки")
	}
	bind(vFact, 204, v1.Resource)
	bind(vFact, 204, v1.Resource)
	if len(inspect(fact).Sources) != 1 {
		t.Fatal("дубликат источника")
	}
	bind(v1.Sources[0], 403, vFact)
	sdCheck(t, n.st.MarkAttachment(n.FileID, "", "", 0, "", fmt.Sprintf("Другая сводка %d", n.FileID)))
	v2 := inspect(summary)
	if v2.Resource.Version == v1.Resource.Version || len(v2.Dependents) != 0 || len(inspect(v1.Resource).Dependents) != 1 {
		t.Fatal("смешаны версии сводки")
	}
	bind(vFact, 403, v1.Resource)
	wsRequest(t, n.URL, r.Owner, "POST", base, `{"kind":"secrets","key":"1"}`, 403)
}
