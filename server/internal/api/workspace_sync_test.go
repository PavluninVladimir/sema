package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type wsSettingsReply struct {
	status    int
	tag, body string
	err       error
}

// Отдельное соединение с тем же экземпляром. В тесте за форму отвечает
// один клиент, другой сохраняет правку или теряет право до ответа.
func wsReadConditional(ctx context.Context, url, key, tag string) wsSettingsReply {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return wsSettingsReply{err: err}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return wsSettingsReply{err: err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if res.Header.Get("Cache-Control") != "no-store" {
		err = fmt.Errorf("общий кэш разрешён")
	}
	return wsSettingsReply{res.StatusCode, res.Header.Get("ETag"), string(data), err}
}

func wsWaiting(t *testing.T, s *Server, count int) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for {
		s.live.mu.Lock()
		total := 0
		for _, n := range s.live.n {
			total += n
		}
		s.live.mu.Unlock()
		if total == count {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("активных подписок %d, ожидали %d", total, count)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWorkspaceSettingsTwoClients(t *testing.T) {
	n, r, space := wsSearchNode(t)
	path := wsRoot + space + "/settings"
	srv := New(n.eng)
	second := httptest.NewServer(srv.Handler())
	defer second.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	url := second.URL + path
	first := wsReadConditional(ctx, url, r.Owner, "")
	sdCheck(t, first.err)
	if first.status != 200 || first.tag == "" {
		t.Fatal("нет версии формы")
	}
	same := wsReadConditional(ctx, url, r.Owner, first.tag)
	sdCheck(t, same.err)
	if same.status != 304 || same.body != "" || same.tag != first.tag {
		t.Fatal("повторное чтение вернуло форму")
	}
	member := wsIssue(t, r, space, `{"account":"alex","role":"member"}`)
	denied := wsReadConditional(ctx, url+"?wait=1", member, first.tag)
	sdCheck(t, denied.err)
	if denied.status != 403 || denied.tag != "" {
		t.Fatal("посторонний смог сверить версию")
	}
	const key = "chats.nudge_max"
	initial := wsFields(t, first.body)[key]
	draft := store.WorkspaceForm{Schema: 1, Scope: "instance", Changes: []store.WorkspaceEdit{{Key: key, Expected: &initial.Revision, Value: new(string)}}}
	*draft.Changes[0].Value = "9"
	replies := make(chan wsSettingsReply, 1)
	go func() { replies <- wsReadConditional(ctx, url+"?wait=1", r.Owner, first.tag) }()
	wsWaiting(t, srv, 1)
	patch := fmt.Sprintf(`{"schema":1,"scope":"instance","changes":[{"key":%q,"expected":%d,"value":"7"}]}`, key, initial.Revision)
	wsRequest(t, n.URL, r.Owner, "PUT", path, patch, 200)
	changed := <-replies
	sdCheck(t, changed.err)
	if changed.status != 200 || changed.tag == "" || changed.tag == first.tag {
		t.Fatal("клиент пропустил изменение")
	}
	current := wsFields(t, changed.body)[key]
	if current.Value == nil || *current.Value != "7" || current.Revision != initial.Revision+1 {
		t.Fatal("чужая правка потеряна")
	}
	// Запоздалое сохранение не имеет права подменять версию черновика.
	save := func(status int) string {
		data, err := json.Marshal(draft)
		sdCheck(t, err)
		return wsRequest(t, second.URL, r.Owner, "PUT", path, string(data), status)
	}
	var conflict struct {
		Conflicts []store.WorkspaceSetting `json:"conflicts"`
	}
	sdCheck(t, json.Unmarshal([]byte(save(409)), &conflict))
	if len(conflict.Conflicts) != 1 || conflict.Conflicts[0].Key != key || conflict.Conflicts[0].Revision != current.Revision || conflict.Conflicts[0].Value == nil || *conflict.Conflicts[0].Value != "7" || *draft.Changes[0].Value != "9" || n.eng.NudgeMax() != 7 {
		t.Fatal("нельзя сопоставить серверное значение и черновик")
	}
	// Выбор повторного применения моделируется явно, без фонового повтора.
	draft.Changes[0].Expected = &current.Revision
	save(200)
	if n.eng.NudgeMax() != 9 {
		t.Fatal("выбранная правка не применена")
	}
	resumed := wsReadConditional(ctx, url+"?wait=1", r.Owner, changed.tag)
	sdCheck(t, resumed.err)
	if resumed.status != 200 || resumed.tag == changed.tag || resumed.tag == "" || strings.Contains(resumed.body, r.Owner) {
		t.Fatal("изменение между подключениями потеряно")
	}
	go func() { replies <- wsReadConditional(ctx, url+"?wait=1", r.Owner, resumed.tag) }()
	wsWaiting(t, srv, 1)
	sdCheck(t, n.st.SetSetting(key, "5"))
	legacy := <-replies
	sdCheck(t, legacy.err)
	if legacy.status != 200 || legacy.tag == resumed.tag || n.eng.NudgeMax() != 5 {
		t.Fatal("изменение через прежнюю форму потеряно")
	}
	wsWaiting(t, srv, 0)
}

func TestWorkspaceSettingsWaitAccess(t *testing.T) {
	n, r, space := wsSearchNode(t)
	srv := New(n.eng)
	second := httptest.NewServer(srv.Handler())
	defer second.Close()
	url := second.URL + wsRoot + space + "/settings"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := wsReadConditional(ctx, url, r.Owner, "")
	sdCheck(t, first.err)
	if first.tag == "" {
		t.Fatal("нет версии для ожидания")
	}
	sdCheck(t, n.st.SetSetting("ui.ws_per_session", "1"))
	// Сам предел входит в форму, поэтому перечитываем ревизию.
	first = wsReadConditional(ctx, url, r.Owner, "")
	sdCheck(t, first.err)
	if srvLimit := n.eng.LiveSettings().PerSession; srvLimit != 1 {
		t.Fatalf("предел соединений %d", srvLimit)
	}
	wait := url + "?wait=1"
	replies := make(chan wsSettingsReply, 1)
	go func() { replies <- wsReadConditional(ctx, wait, r.Owner, first.tag) }()
	wsWaiting(t, srv, 1)
	limited := wsReadConditional(ctx, wait, r.Owner, first.tag)
	sdCheck(t, limited.err)
	if limited.status != 429 || limited.tag != "" {
		t.Fatal("не применён предел")
	}
	cancel()
	if reply := <-replies; reply.err == nil {
		t.Fatal("отмена не прервала запрос")
	}
	wsWaiting(t, srv, 0)
	ctx2, stop := context.WithCancel(t.Context())
	defer stop()
	go func() { replies <- wsReadConditional(ctx2, wait, r.Owner, first.tag) }()
	wsWaiting(t, srv, 1)
	owner, ok := n.st.TokenByValue(n.Owner)
	if !ok {
		t.Fatal("нет владельца")
	}
	sdCheck(t, n.st.RevokeToken(owner.ID))
	sdCheck(t, n.st.SetSetting("chats.nudge_max", "8"))
	reply := <-replies
	sdCheck(t, reply.err)
	if reply.status != 403 || reply.tag != "" || strings.Contains(reply.body, "chats.nudge_max") {
		t.Fatal("подписка пережила отзыв")
	}
	wsWaiting(t, srv, 0)
}

func TestWorkspaceSettingsWaitUnchanged(t *testing.T) {
	n, r, space := wsSearchNode(t)
	sdCheck(t, n.st.SetSetting("ui.poll_s", "2"))
	url := n.URL + wsRoot + space + "/settings"
	first := wsReadConditional(t.Context(), url, r.Owner, "")
	sdCheck(t, first.err)
	if first.tag == "" || first.status != http.StatusOK {
		t.Fatal("нет версии")
	}
	notify := n.st.WorkspaceSettingsChanged()
	sdCheck(t, n.st.SetSetting("chat.read.999", "1"))
	select {
	case <-notify:
		t.Fatal("побочная отметка чтения разбудила все формы")
	default:
	}
	start := time.Now()
	same := wsReadConditional(t.Context(), url+"?wait=1", r.Owner, first.tag)
	sdCheck(t, same.err)
	if same.status != http.StatusNotModified || same.body != "" || same.tag != first.tag || time.Since(start) < time.Duration(n.eng.LiveSettings().PollS)*time.Second {
		t.Fatal("не выдержано время ожидания неизменившейся формы или переданы данные")
	}
	sdCheck(t, n.st.SetSetting("chats.nudge_max", "8"))
	select {
	case <-notify:
	default:
		t.Fatal("внешнее изменение не разбудило ожидающих")
	}
}
