package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func wsFields(t *testing.T, raw string) map[string]store.WorkspaceSetting {
	t.Helper()
	var reply struct {
		Schema int                      `json:"schema"`
		Items  []store.WorkspaceSetting `json:"items"`
	}
	sdCheck(t, json.Unmarshal([]byte(raw), &reply))
	if reply.Schema != 1 {
		t.Fatal("неверная схема")
	}
	out := map[string]store.WorkspaceSetting{}
	for _, v := range reply.Items {
		if _, ok := out[v.Key]; ok {
			t.Fatal("повтор параметра")
		}
		out[v.Key] = v
	}
	return out
}

func TestWorkspaceSettingsRoundTrip(t *testing.T) {
	n, r, space := wsSearchNode(t)
	settings := wsRoot + space + "/settings"
	other := wsIssue(t, r, space, `{"account":"alex","role":"admin"}`)
	wsRequest(t, n.URL, other, "GET", settings, "", 403)
	wsRequest(t, n.URL, n.Token, "GET", settings, "", 403)
	const private = "/Users/fixture/hidden-path"
	sdCheck(t, n.st.SetSetting("agents.listen", private))
	raw := wsRequest(t, n.URL, r.Owner, "GET", settings, "", 200)
	if strings.Contains(raw, private) {
		t.Fatal("утечка адреса")
	}
	initial := wsFields(t, raw)
	if len(initial) != len(store.SettingDefs()) || !initial["agents.listen"].Locked || initial["agents.listen"].Effective != nil {
		t.Fatal("неполный или открытый каталог")
	}
	const first = "chats.nudge_max"
	const second = "agents.off_notify_s"
	one, two := initial[first], initial[second]
	if one.Locked || two.Locked || one.Effective == nil || *one.Effective != "3" {
		t.Fatal("поля должны быть доступны")
	}
	patch := func(a, b string) string {
		return fmt.Sprintf(`{"schema":1,"scope":"instance","changes":[{"key":%q,"expected":%d,"value":%q},{"key":%q,"expected":%d,"value":%q}]}`, first, one.Revision, a, second, two.Revision, b)
	}
	input := patch("7", "43")
	was := n.st.LastChange()
	wsRequest(t, n.URL, other, "PUT", settings, input, 403)
	wsRequest(t, n.URL, n.Owner, "PUT", settings, patch("7", "-1"), 400)
	for _, bad := range []string{strings.Replace(input, "instance", "project", 1), strings.Replace(input, `"schema":1`, `"schema":2`, 1), strings.Replace(input, second, first, 1), strings.Replace(input, second, "unknown", 1)} {
		wsRequest(t, n.URL, n.Owner, "PUT", settings, bad, 400)
	}
	wsRequest(t, n.URL, n.Owner, "PUT", settings, strings.Replace(input, second, "agents.listen", 1), 403)
	preview := wsFields(t, wsRequest(t, n.URL, n.Owner, "POST", settings+"/check", input, 200))
	if len(preview) != 2 || *preview[first].Effective != "7" || n.eng.NudgeMax() != 3 || n.st.LastChange() != was {
		t.Fatal("предпросмотр или отказ изменил состояние")
	}
	owner, _ := n.st.TokenByValue(n.Owner)
	var form store.WorkspaceForm
	sdCheck(t, json.Unmarshal([]byte(input), &form))
	check, err := n.st.ApplyWorkspaceForm(owner, space, form, true)
	sdCheck(t, err)
	if *check[0].Effective != *preview[first].Effective {
		t.Fatal("ядро и HTTP разошлись")
	}
	actual := wsFields(t, wsRequest(t, n.URL, n.Owner, "PUT", settings, input, 200))
	if actual[first].Revision != one.Revision+1 || actual[second].Revision != two.Revision+1 || n.eng.NudgeMax() != 7 || n.st.Setting(second, "") != "43" {
		t.Fatal("форма не применилась")
	}
	stale := wsRequest(t, n.URL, n.Owner, "PUT", settings, patch("1", "2"), 409)
	if !strings.Contains(stale, "conflicts") || n.eng.NudgeMax() != 7 || n.st.Setting(second, "") != "43" {
		t.Fatal("потеря изменений")
	}
	sdCheck(t, n.st.SetSetting(second, "62"))
	next := fmt.Sprintf(`{"schema":1,"scope":"instance","changes":[{"key":%q,"expected":%d,"reset":true}]}`, first, actual[first].Revision)
	changed := strings.Replace(next, first, second, 1)
	wsRequest(t, n.URL, n.Owner, "PUT", settings, changed, 409)
	reset := wsFields(t, wsRequest(t, n.URL, n.Owner, "PUT", settings, next, 200))
	if reset[first].Source != "default" || reset[first].Defined || n.eng.NudgeMax() != 3 || n.st.Setting(second, "") != "62" {
		t.Fatal("сброс одного ключа задел соседний")
	}
	history := wsRequest(t, n.URL, n.Owner, "GET", settings+"/history?key="+first, "", 200)
	if !strings.Contains(history, `"removed":true`) || strings.Contains(history, "old_val") {
		t.Fatal("неверная история формы")
	}
	wsRequest(t, n.URL, other, "GET", settings+"/history?key="+first, "", 403)
}

func TestWorkspaceSettingsConcurrentAndRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state.db")
	s, err := store.Open(dir)
	sdCheck(t, err)
	var key string
	sdCheck(t, s.InitWorkspaceOwner(func(v string) error { key = v; return nil }))
	owner, _ := s.TokenByValue(key)
	m, err := s.WorkspaceSelf(owner)
	sdCheck(t, err)
	const field = "chats.nudge_max"
	var rev int64

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, value := range []string{"11", "12"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ApplyWorkspaceForm(owner, m.Workspace, store.WorkspaceForm{Schema: 1, Scope: "instance", Changes: []store.WorkspaceEdit{{Key: field, Expected: &rev, Value: &value}}}, false)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok, stale := 0, 0
	for err := range errs {
		switch err {
		case nil:
			ok++
		case store.ErrSettingsStale:
			stale++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatal("гонка клиентов", ok, stale)
	}
	original := s.Setting(field, "")
	sdCheck(t, s.Close())
	s, err = store.Open(dir)
	sdCheck(t, err)
	defer s.Close()
	fields, err := s.WorkspaceSettings(owner, m.Workspace)
	sdCheck(t, err)
	for _, f := range fields {
		if f.Key == field {
			if f.Revision != 1 || f.Value == nil || *f.Value != original {
				t.Fatal("изменились ревизия или значение")
			}
			return
		}
	}
	t.Fatal("настройка не найдена")
}
func TestWorkspaceSettingsRollbackOnLogFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.db")
	s, err := store.Open(file)
	sdCheck(t, err)
	defer s.Close()
	var key string
	sdCheck(t, s.InitWorkspaceOwner(func(v string) error { key = v; return nil }))
	owner, _ := s.TokenByValue(key)
	m, err := s.WorkspaceSelf(owner)
	sdCheck(t, err)
	db, err := sql.Open("sqlite", file)
	sdCheck(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER reject_second BEFORE INSERT ON settings_log WHEN NEW.key='agents.off_notify_s' BEGIN SELECT RAISE(ABORT,'test rollback');END`)
	sdCheck(t, err)
	rev := int64(0)
	v := "5"
	log := s.LastChange()
	form := store.WorkspaceForm{Schema: 1, Scope: "instance", Changes: []store.WorkspaceEdit{{Key: "chats.nudge_max", Expected: &rev, Value: &v}, {Key: "agents.off_notify_s", Expected: &rev, Value: &v}}}
	if _, err = s.ApplyWorkspaceForm(owner, m.Workspace, form, false); err == nil {
		t.Fatal("ошибка журнала не остановила сохранение")
	}
	if s.LastChange() != log || s.Setting("chats.nudge_max", "") != "" || s.Setting("agents.off_notify_s", "") != "" {
		t.Fatal("осталась половина формы")
	}
	if _, err = s.ApplyWorkspaceForm(owner, m.Workspace, form, true); err != nil {
		t.Fatal("не откатились ревизии", err)
	}
}
