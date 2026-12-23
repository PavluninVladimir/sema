package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWorkspaceAuditIsScoped(t *testing.T) {
	n, r, space := wsSearchNode(t)
	base := wsRoot + space + "/"
	data := fmt.Sprintf(`{"account":"alex","role":"reviewer","rules":[{"file":%d,"action":"view","effect":"allow"}]}`, n.FileID)
	key := wsIssue(t, r, space, data)
	stranger := wsIssue(t, r, space, `{"account":"visitor","role":"reviewer"}`)
	file := fmt.Sprintf("files/%d", n.FileID)
	wsRequest(t, n.URL, key, "GET", base+file, "", 200)
	wsRequest(t, n.URL, stranger, "GET", base+file, "", 403)
	wsRequest(t, n.URL, stranger, "PUT", base+"blocks", `{"actions":[]}`, 403)
	wsHits(t, n.URL, key, base+"search", `{"query":"закрытый запрос"}`)
	history := func(key string) []store.WorkspaceRecord {
		raw := wsRequest(t, n.URL, key, "GET", base+"history", "", 200)
		for _, hidden := range []string{"закрытый запрос", "Вложение", n.Marker, r.Owner, stranger, key} {
			if strings.Contains(raw, hidden) {
				t.Fatal("закрытые данные в журнале")
			}
		}
		var got []store.WorkspaceRecord
		sdCheck(t, json.Unmarshal([]byte(raw), &got))
		return got
	}
	personal := history(key)
	if len(personal) != 2 || personal[1].Operation != "read" || personal[1].Version != "" || personal[1].File != 0 {
		t.Fatal("неверный личный журнал")
	}
	for _, record := range personal {
		if record.Account != "alex" {
			t.Fatal("другое членство")
		}
	}
	all := history(r.Owner)
	if len(all) != 6 || all[1].Effect != "deny" || all[2].Effect != "deny" || all[3].File != n.FileID || all[3].Version == "" {
		t.Fatal("неверная проверка владельца", len(all))
	}
	next := wsIssue(t, r, space, data)
	if len(history(next)) != 0 {
		t.Fatal("новому ключу выдана прежняя история")
	}
	wsRequest(t, n.URL, key, "GET", base+"history", "", 401)
	wsRequest(t, n.URL, r.Owner, "GET", base+"history?before=bad", "", 400)
}
