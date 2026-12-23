package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/mcp/mcptest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type sdSpace struct {
	ID, Email, Marker string
	Busy              [2]string
}

type sdCases struct {
	Spaces                   []sdSpace
	Area, File, Event, Model string
	T01                      struct {
		Window   [2]string
		Minutes  int
		Expected [][2]string
	}
	T06 struct {
		Grants [][2]string
		Denied [2]string
		Views  []string
	}
	T33 struct {
		Space, Remove    string
		Clients          []string
		ExpectedRevision int
	}
	T34 struct {
		Space, Operation, Expected string
		Manual, Obfuscate          bool
		ExternalCalls              int
	}
	T35 struct {
		Space, Actor, Purpose, Classification, Expected string
		Routes                                          []string
		ExternalCalls                                   int
	}
}

func sdCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sdRead(t *testing.T) sdCases {
	t.Helper()
	file, err := os.Open("testdata/workspaces.json")
	sdCheck(t, err)
	defer file.Close()
	var c sdCases
	d := json.NewDecoder(file)
	d.DisallowUnknownFields()
	sdCheck(t, d.Decode(&c))
	if len(c.Spaces) != 3 || c.Area == "" || c.File == "" || c.Model == "" || c.Event == "" {
		t.Fatal("неполное описание стенда")
	}
	seen := map[string]bool{}
	for _, s := range c.Spaces {
		if (s.ID != "L" && s.ID != "A" && s.ID != "B") || !strings.HasSuffix(s.Email, "@example.org") || strings.TrimRight(s.Marker, "0123456789") == s.Marker || strings.TrimRight(s.Marker, "0123456789") == "" {
			t.Fatal("небезопасный или неполный синтетический профиль")
		}
		for _, v := range []string{s.ID, s.Email, s.Marker} {
			if v == "" || seen[v] {
				t.Fatalf("повтор или пустой параметр %q", v)
			}
			seen[v] = true
		}
	}
	for _, id := range []string{"L", "A", "B"} {
		if !seen[id] {
			t.Fatalf("нет участника %s", id)
		}
	}
	return c
}

// В родительский процесс не отправляем SQLite, события и тексты памяти.
// Ключи действуют только до закрытия соответствующего httptest.Server.
type sdEndpoint struct {
	URL, Token, Reader, Operator, Owner string
	FileID, FactID                      int64
	Start, End                          time.Time
}
type sdNode struct {
	sdSpace
	sdEndpoint
	st    *store.Store
	eng   *engine.Engine
	srv   *httptest.Server
	mock  *mcptest.Server
	calls atomic.Int64
}

// Внешние провайдеры заменены локальными обработчиками. Почтовый
// опрос, планировщик и сетевое обнаружение не запускаются.
func sdLocal(t *testing.T, c sdCases, space sdSpace) *sdNode {
	t.Helper()
	previous := llm.OnCall
	t.Cleanup(func() { llm.OnCall = previous })
	n := &sdNode{sdSpace: space}

	dir := t.TempDir()
	env := "SD01_KEY_" + space.ID
	t.Setenv(env, rand.Text())
	st, err := store.Open(filepath.Join(dir, "sema.db"))
	sdCheck(t, err)
	n.st = st
	t.Cleanup(func() { sdCheck(t, st.Close()) })
	conf := &config.Config{Data: dir, KeyEnv: env}
	conf.Files.Dir = filepath.Join(dir, "files")
	sdCheck(t, st.SetSetting(auth.SettingLocalOpen, "false"))
	n.eng, err = engine.New(conf, st)
	sdCheck(t, err)
	sdCheck(t, st.SaveAccounts([]*store.Account{{Name: "inbox", Email: space.Email, Host: "imap.example.org", Port: 993}}))
	n.Token, err = st.AddToken("owner-"+space.ID, []string{"all"})
	sdCheck(t, err)
	sdCheck(t, st.SaveMemoryArea(&store.MemoryArea{Name: c.Area, Title: "Проект"}))
	n.FactID, err = st.SaveMemory(&store.Memory{Area: c.Area, Text: "Сводка " + space.Marker, Kind: store.MemFact, Agent: space.ID})
	sdCheck(t, err)
	event := calendar.Event{ID: c.Event, Calendar: "local", Title: "Встреча " + space.Marker, Notes: "Заметка " + space.Marker, Zone: "UTC"}
	sdCheck(t, event.ValidateTime("2026-12-21", space.Busy[0], "2026-12-21", space.Busy[1]))
	sdCheck(t, st.SaveCalendarEvent(event))
	f, created, err := n.eng.AddFile(t.Context(), c.File, "text/plain", []byte("Вложение "+space.Marker), engine.FileSource{Kind: "upload", Ref: "same"}, nil)
	sdCheck(t, err)
	if !created {
		t.Fatal("ожидался новый файл")
	}
	n.FileID = f.ID
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "неожиданный вызов", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"готов"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(model.Close)
	for _, name := range []string{c.Model, c.T33.Remove} {
		sdCheck(t, n.eng.AddModel(engine.ModelConf{Name: name, Model: name, Type: "openai", BaseURL: model.URL + "/v1"}))
	}
	n.mock = mcptest.New(t, true)
	n.mock.AuthRequired = false
	sdCheck(t, st.SaveMCPServer(&store.MCPServer{Name: "fixture", URL: n.mock.URL(), Enabled: true, Tools: []string{"task_list", "task_create"}}))
	sdCheck(t, st.SetMCPRules("fixture", map[string]string{"task_list": engine.PolicyAllow, "task_create": engine.PolicyAsk}, engine.PolicyDeny))
	n.srv = httptest.NewServer(New(n.eng).Handler())
	t.Cleanup(n.srv.Close)
	n.URL = n.srv.URL
	return n
}

// Каждому ядру нужен свой процесс. В частности, llm.OnCall установлен
// на весь процесс, три вызова engine.New делили бы обработчик расходов.
func sdServe(t *testing.T, c sdCases, space sdSpace) {
	t.Helper()
	n := sdLocal(t, c, space)
	area, ok := n.st.MemoryArea(c.Area)
	if !ok || area.Title != "Проект" {
		t.Fatal("не найдена область")
	}
	event, err := n.st.CalendarEvent(c.Event)
	sdCheck(t, err)
	if event.Title != "Встреча "+n.Marker || event.Notes != "Заметка "+n.Marker {
		t.Fatal("подмена события")
	}
	for _, source := range c.Spaces {
		files, err := n.st.SearchFiles(source.Marker, 10)
		sdCheck(t, err)
		facts, _, err := n.st.MemoriesByFTS(source.Marker, 10)
		sdCheck(t, err)
		if n.ID == source.ID {
			if len(files) != 1 || files[0].ID != n.FileID || files[0].Filename != c.File || len(facts) != 1 || facts[0].ID != n.FactID || facts[0].Area != c.Area {
				t.Fatalf("%s: неверный результат поиска (%d файлов, %d фактов)", n.ID, len(files), len(facts))
			}
		} else {

			if len(files)+len(facts) != 0 {
				t.Fatalf("%s получил чужой результат", n.ID)
			}
		}
	}

	win := sdWindow(t, c.T01.Window)
	events, err := n.st.CalendarEvents(win.start, win.end)
	sdCheck(t, err)
	if len(events) != 1 || events[0].ID != c.Event {
		t.Fatal("неверный источник интервала")
	}
	n.Start, n.End = events[0].Start, events[0].End
	n.Operator, err = n.st.AddToken("operator", []string{"actions", "ui"})
	sdCheck(t, err)
	for _, pair := range c.T06.Grants {
		if space.ID != pair[0] {
			continue
		}
		sdCheck(t, n.st.MarkAttachment(n.FileID, "", "", 0, "", "Сводка "+space.Marker))
		n.Reader, err = n.st.AddToken("read-"+pair[1], []string{"files", "ui"})
		sdCheck(t, err)
	}
	sdCheck(t, n.st.InitWorkspaceOwner(func(key string) error { n.Owner = key; return nil }))
	sdCheck(t, json.NewEncoder(os.Stdout).Encode(n.sdEndpoint))
	// Родитель завершил запросы. До остановки сверяем локальные журналы.
	var want struct{ Calls, Denied int }
	sdCheck(t, json.NewDecoder(os.Stdin).Decode(&want))
	calls, _, fails := n.st.ModelCallStat(time.Unix(0, 0))
	if int(n.calls.Load()) != want.Calls || calls != want.Calls || fails != 0 || len(n.mock.Requests()) != 0 {
		t.Fatalf("%s: запросы модели %d, журнал %d, ошибки %d, MCP %d", n.ID, n.calls.Load(), calls, fails, len(n.mock.Requests()))
	}
	if want.Denied != 0 {
		entries, err := n.st.AccessLog(30)
		sdCheck(t, err)
		denied := 0
		for _, e := range entries {
			if e.Status == 401 {
				denied++
			}
			for _, key := range []string{n.Token, n.Reader, n.Operator, n.Owner} {
				if key != "" && (strings.Contains(e.Path, key) || strings.Contains(e.Who, key)) {
					t.Fatal("токен в журнале доступа")
				}
			}
		}
		if denied != want.Denied {
			t.Fatalf("%s: отказов %d, ожидалось %d", n.ID, denied, want.Denied)
		}
	}
}

type sdRemote struct {
	sdSpace
	sdEndpoint
	Calls, Denied int
	shutdown      func()
}

func sdStart(t *testing.T, c sdCases) map[string]*sdRemote {
	t.Helper()
	bin, err := os.Executable()
	sdCheck(t, err)
	nodes := map[string]*sdRemote{}
	for _, space := range c.Spaces {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, bin, "-test.run=^TestSD01Isolation$", "-test.timeout=80s")
		cmd.Env = []string{"SD01_NODE=" + space.ID, "HOME=" + dir, "USERPROFILE=" + dir, "TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir, "PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot")}
		var logs bytes.Buffer
		cmd.Stderr = &logs
		in, err := cmd.StdinPipe()
		sdCheck(t, err)
		out, err := cmd.StdoutPipe()
		sdCheck(t, err)
		sdCheck(t, cmd.Start())
		n := &sdRemote{sdSpace: space}
		n.shutdown = sync.OnceFunc(func() {
			err := json.NewEncoder(in).Encode(struct{ Calls, Denied int }{n.Calls, n.Denied})
			in.Close()
			tail, _ := io.ReadAll(out)
			if exit := cmd.Wait(); exit != nil || err != nil {
				t.Errorf("узел %s: %v, %v, %s %s", n.ID, exit, err, tail, logs.String())
			}
		})
		t.Cleanup(n.shutdown)
		sdCheck(t, json.NewDecoder(out).Decode(&n.sdEndpoint))
		if n.Token == "" || !strings.HasPrefix(n.URL, "http://127.0.0.1:") {
			t.Fatalf("узел %s не запущен на петле", space.ID)
		}
		nodes[n.ID] = n
	}
	return nodes
}

func (n *sdRemote) request(t *testing.T, token, path string, phone bool, form url.Values, status int) string {
	t.Helper()
	method := "GET"
	if form != nil {
		method = "POST"
	}
	body := form.Encode()
	if path == "/api/action" {
		raw, err := json.Marshal(actionRequest{Action: form.Get("action"), Target: form.Get("target"), Screen: form.Get("screen")})
		sdCheck(t, err)
		body = string(raw)
	}
	r, err := http.NewRequestWithContext(t.Context(), method, n.URL+path, strings.NewReader(body))
	sdCheck(t, err)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if phone {
		r.Header.Set("X-Sema-Phone", "1")
	}
	if path == "/api/action" {
		r.Header.Set("Content-Type", "application/json")
	} else if form != nil || path == "/ui" || strings.HasPrefix(path, "/ui?") {
		r.Header.Set("HX-Request", "true")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	cl := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	cl.Timeout = 10 * time.Second
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cl.Do(r)
	sdCheck(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	sdCheck(t, err)
	if resp.StatusCode != status {
		t.Fatalf("узел %s, %s %s: получен HTTP %d, ожидался %d", n.ID, method, path, resp.StatusCode, status)
	}
	return string(data)
}

func TestSD01Isolation(t *testing.T) {
	c := sdRead(t)
	if id := os.Getenv("SD01_NODE"); id != "" {
		for _, space := range c.Spaces {
			if id == space.ID {
				sdServe(t, c, space)
				return
			}
		}
		t.Fatal("неизвестный экземпляр")
	}
	nodes := sdStart(t, c)
	for _, n := range nodes {
		if n.FileID < 1 || n.FactID < 1 || n.FileID != nodes["L"].FileID || n.FactID != nodes["L"].FactID {
			t.Fatal("нет коллизии локальных ID")
		}
		path := fmt.Sprintf("/api/files/%d", n.FileID)
		if got := n.request(t, n.Token, path, false, nil, 200); got != "Вложение "+n.Marker {
			t.Errorf("%s: содержимое файла", n.ID)
		}
		n.request(t, "", path, false, nil, 401)
		for _, source := range nodes {
			if n != source {
				n.request(t, source.Token, path, false, nil, 401)
			}
		}
		t.Logf("%s: совпадают ID файла %d, факта %d и события %s, метка только своя", n.ID, n.FileID, n.FactID, c.Event)
	}
}

// Сверяемся с тем же реестром, из которого строятся формы. При добавлении
// параметра нужно зафиксировать место чтения и границу прав.
func TestSD01SettingsInventory(t *testing.T) {
	raw, err := os.ReadFile("testdata/workspace_settings.tsv")
	sdCheck(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	actual := map[string]string{}
	for _, d := range store.SettingDefs() {
		actual[d.Key] = fmt.Sprintf("%s\t%t", d.Kind, d.Careful)
	}
	for i, line := range lines[1:] {
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			t.Fatalf("строка %d: нужно семь полей", i+2)
		}
		for _, v := range f {
			if strings.TrimSpace(v) == "" {
				t.Fatalf("строка %d: нет описания", i+2)
			}
		}
		if actual[f[0]] != f[1]+"\t"+f[2] {
			t.Fatalf("неизвестный, повторный или изменённый параметр %s", f[0])
		}
		delete(actual, f[0])
	}
	for key := range actual {
		t.Errorf("нет в инвентаризации: %s", key)
	}
}
