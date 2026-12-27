package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestWorkspaceDraftConflicts(t *testing.T) {
	n, r, space := wsSearchNode(t)
	screen := entityAddr(watchScreen, "", workTabChats)
	path := "/api/ui?screen=" + url.QueryEscape(screen)
	type field struct{ Name, Value, Revision string }
	read := func() map[string]field {
		doc := r.request(t, n.Token, path, false, nil, 200)
		var page struct{ Components []struct{ Fields []field } }
		sdCheck(t, json.Unmarshal([]byte(doc), &page))
		out := map[string]field{}
		for _, c := range page.Components {
			for _, f := range c.Fields {
				out[f.Name] = f
			}
		}
		return out
	}
	before := read()
	a, b := before["nudge_max"], before["nudge_after"]
	if a.Revision == "" || b.Revision == "" || a.Value != "3" {
		t.Fatalf("нет исходной версии поля формы %s %q", screen, a.Revision)
	}
	for _, phone := range []bool{false, true} {
		html := r.request(t, n.Token, "/ui?screen="+url.QueryEscape(screen), phone, nil, 200)
		if !strings.Contains(html, `data-revision="`+a.Revision+`"`) {
			t.Fatal("Web не получил версию")
		}
	}
	saveWeb := func(expected, value string, want int) string {
		data := url.Values{"action": {"set_chat_settings"}, "screen": {screen}, "nudge_max": {value}, "_rev.nudge_max": {expected}, "nudge_after": {"19"}, "_rev.nudge_after": {b.Revision}}
		request, err := http.NewRequestWithContext(t.Context(), "POST", n.URL+"/do", strings.NewReader(data.Encode()))
		sdCheck(t, err)
		request.Header.Set("Authorization", "Bearer "+n.Token)
		request.Header.Set("HX-Request", "true")
		request.Header.Set("X-Sema-Save", "1")
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(request)
		sdCheck(t, err)
		defer resp.Body.Close()
		msg, err := io.ReadAll(resp.Body)
		sdCheck(t, err)
		if resp.StatusCode != want || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("вместо %d получено %d", want, resp.StatusCode)
		}
		return string(msg)
	}
	api := func(rev, value string) string {
		body, err := json.Marshal(actionRequest{Action: "set_chat_settings", Screen: screen, Params: map[string]string{"nudge_max": value, "_rev.nudge_max": rev}})
		sdCheck(t, err)
		return string(body)
	}
	verifyConflict := func(raw string, now string) string {
		var reply struct{ Conflicts []field }
		sdCheck(t, json.Unmarshal([]byte(raw), &reply))
		if len(reply.Conflicts) != 1 || reply.Conflicts[0].Name != "nudge_max" || reply.Conflicts[0].Value != now || reply.Conflicts[0].Revision == "" {
			t.Fatal("нет безопасного описания расхождения")
		}
		return reply.Conflicts[0].Revision
	}
	member := wsIssue(t, r, space, `{"account":"alex","role":"admin"}`)
	wsRequest(t, n.URL, member, "POST", "/api/action", api(a.Revision, "7"), 403)
	// Изменение из API пространства должно сделать старую форму устаревшей.
	rev, err := strconv.ParseInt(a.Revision, 10, 64)
	sdCheck(t, err)
	wsRequest(t, n.URL, r.Owner, "PUT", wsRoot+space+"/settings", fmt.Sprintf(`{"schema":1,"scope":"instance","changes":[{"key":"chats.nudge_max","expected":%d,"value":"7"}]}`, rev), 200)
	was := n.st.LastChange()
	newer := verifyConflict(saveWeb(a.Revision, "9", 409), "7")
	if read()["nudge_after"] != b || n.st.LastChange() != was {
		t.Fatal("частичное сохранение")
	}
	sdCheck(t, n.st.SetSetting("chats.nudge_max", "8"))
	latest := verifyConflict(wsRequest(t, n.URL, n.Token, "POST", "/api/action", api(newer, "9"), 409), "8")
	if latest == newer || n.eng.NudgeMax() != 8 {
		t.Fatal("устаревший повтор принят")
	}
	if !strings.Contains(saveWeb(latest, "9", 200), `"ок":true`) || n.eng.NudgeMax() != 9 || read()["nudge_after"].Value != "19" {
		t.Fatal("выбор человека не применился")
	}
	saveWeb("broken", "10", 422)
	if n.eng.NudgeMax() != 9 {
		t.Fatal("повреждённая версия прошла как старая форма")
	}
}
