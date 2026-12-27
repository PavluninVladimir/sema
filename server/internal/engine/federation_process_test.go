package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/ca"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func fedOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fedFile(t *testing.T, home, name string, v any) {
	t.Helper()
	b, e := json.Marshal(v)
	fedOK(t, e)
	p := filepath.Join(home, name)
	fedOK(t, os.WriteFile(p+".tmp", b, 0600))
	fedOK(t, os.Rename(p+".tmp", p))
}
func waitFed(t *testing.T, home, name string, dst any) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if b, e := os.ReadFile(filepath.Join(home, name)); e == nil {
			if dst != nil {
				fedOK(t, json.Unmarshal(b, dst))
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("не дождались", name)
}

func TestFederationProcesses(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	exe, err := os.Executable()
	fedOK(t, err)
	done := make(chan string, 4)
	start := func(bin, test, role string) {
		cmd := exec.CommandContext(ctx, bin, "-test.run=^"+test+"$", "-test.v")
		cmd.Env = append(os.Environ(), "SEMA_FED_TEST_HOME="+home, "SEMA_FED_TEST_ROLE="+role)
		go func() {
			b, err := cmd.CombinedOutput()
			if err != nil {
				done <- fmt.Sprintf("%s: %v %s", role, err, b)
			} else {
				done <- ""
			}
		}()
	}
	for _, role := range []string{"a", "b", "c"} {
		start(exe, "TestFederationNodeProcess", role)
	}
	for _, role := range []string{"a", "b", "c"} {
		waitFed(t, home, role+".node", nil)
	}
	agent := os.Getenv("SEMA_AGENT_TEST_BINARY")
	if agent != "" {
		if !filepath.IsAbs(agent) {
			t.Fatal("нужен абсолютный путь")
		}
		start(agent, "TestFederationRelayProcess", "agent")
	} else {
		fedFile(t, home, "connected", true)
	}
	for range 3 {
		if bad := <-done; bad != "" {
			t.Error("сбой узла", bad)
			cancel()
			return
		}
	}
	fedFile(t, home, "stop", true)
	if agent != "" {
		if bad := <-done; bad != "" {
			t.Fatal(bad)
		}
	}
}

func TestFederationNodeProcess(t *testing.T) {
	home, role := os.Getenv("SEMA_FED_TEST_HOME"), os.Getenv("SEMA_FED_TEST_ROLE")
	if home == "" || role == "" {
		t.Skip("дочерний процесс стенда")
	}
	e, s := newTestEngine(t, "модель", &fakeProvider{answer: "1"})
	key, err := secret.New(uuid.NewString())
	fedOK(t, err)
	s.UseSecretBox(key)
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	fedOK(t, err)
	addr := l.Addr().String()
	l.Close()
	fedOK(t, s.SetSetting("agents.listen", addr))
	fedOK(t, s.SaveSetting(FederationEnabled, "true"))
	code, err := e.NewInvite("machine", RoleResident)
	fedOK(t, err)
	priv, pub, err := ca.NewKey()
	fedOK(t, err)
	cert, root, _, err := e.Enroll(code, pub, []string{"обмен"})
	fedOK(t, err)
	fedOK(t, e.AllowAgent("machine", "обмен", true))
	dir := home
	if role != "a" {
		dir = filepath.Join(home, "semas", role+".test")
	}
	fedOK(t, os.MkdirAll(dir, 0700))
	for name, value := range map[string]string{"root.pem": root, "cert.pem": cert, "key.pem": priv, "name": "machine"} {
		fedOK(t, os.WriteFile(filepath.Join(dir, name), []byte(value), 0600))
	}
	fedFile(t, dir, "sema.json", map[string]string{"провод": addr})
	f := e.Federation()
	n, err := f.Identity()
	fedOK(t, err)
	if os.Getenv("SEMA_AGENT_TEST_BINARY") == "" {
		// В CI одного репозитория заменяется только перенос запечатанных кадров.
		f.Relay = func(c context.Context, _ string, p store.Packet) (store.Packet, error) {
			fedFile(t, home, p.To+"-"+p.ID+".packet", p)
			var answer store.Packet
			waitFed(t, home, p.ID+".answer", &answer)
			return answer, nil
		}
		go func() {
			for ctx.Err() == nil {
				files, _ := filepath.Glob(filepath.Join(home, n.Address+"-*.packet"))
				for _, file := range files {
					var p store.Packet
					raw, err := os.ReadFile(file)
					if err != nil || json.Unmarshal(raw, &p) != nil {
						continue
					}
					os.Remove(file)
					answer, err := f.Receive(ctx, "machine", p)
					if err != nil {
						t.Errorf("%s: %v", role, err)
					}
					fedFile(t, home, p.ID+".answer", answer)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	} else {
		go func() { _ = e.ServeAgents(ctx) }()
	}
	fedFile(t, home, role+".node", n)
	waitFed(t, home, "connected", nil)
	grant := func(group, peer, dir string) {
		_, err := f.Grant(store.FedRule{Group: group, Peer: peer, Direction: dir, Operation: "tasks.count", Version: "1", Resource: "7", User: "owner", Purpose: "review", Class: "project", Fields: []string{"count"}, Mode: "allow", Until: time.Now().Unix() + 300, Remaining: 2, Bytes: 32000})
		fedOK(t, err)
	}
	if role == "a" {
		g, err := f.NewGroup("Рабочая")
		fedOK(t, err)
		for _, other := range []string{"b", "c"} {
			var dest store.FedNode
			waitFed(t, home, other+".node", &dest)
			invite, err := f.Invite("machine", g, time.Minute)
			fedOK(t, err)
			fedFile(t, home, other+".code", invite)
			waitFed(t, home, other+".joined", nil)
			fedOK(t, f.Confirm(ctx, dest.ID, dest.Fingerprint()))
			fedOK(t, f.Ping(ctx, dest.ID))
			fedFile(t, home, other+".confirmed", true)
			waitFed(t, home, other+".ready", nil)
			grant(g, dest.ID, "out")
			r, err := f.Submit(ctx, dest.ID, store.Request{Group: g, Operation: "tasks.count", Version: "1", Resource: "7", User: "owner", Purpose: "review", Class: "project", Fields: []string{"count"}, Deadline: time.Now().Unix() + 120})
			fedOK(t, err)
			if !errors.Is(f.Run(ctx, r.ID), store.ErrFWait) {
				t.Fatal("не отправлено")
			}
			fedFile(t, home, other+".rpc", r.ID)
			waitFed(t, home, other+".processed", nil)
			fedOK(t, f.Run(ctx, r.ID))
			result, err := f.Result(r.ID)
			fedOK(t, err)
			if len(result.Items) != 1 || result.Items[0].Count == nil || *result.Items[0].Count != 1 {
				t.Fatal(result)
			}

		}
		if os.Getenv("SEMA_AGENT_TEST_BINARY") != "" {
			fedFile(t, home, "stop", true)
			until := time.Now().Add(4 * time.Second)
			for f.Online("machine") && time.Now().Before(until) {
				time.Sleep(10 * time.Millisecond)
			}
			var b store.FedNode
			waitFed(t, home, "b.node", &b)
			if f.Online("machine") || f.Ping(ctx, b.ID) == nil {
				t.Fatal("канал остался после остановки агента")
			}
			fedOK(t, s.CreateTask(&store.Task{Title: "локальная", Kind: "prompt", ChatID: 7}))
		}
		fedFile(t, home, "done", true)
	} else {
		var other store.FedNode
		waitFed(t, home, "a.node", &other)
		var invite string
		waitFed(t, home, role+".code", &invite)
		_, err := f.Join(ctx, "machine", invite)
		fedOK(t, err)
		fedOK(t, f.Confirm(ctx, other.ID, other.Fingerprint()))
		fedFile(t, home, role+".joined", true)
		waitFed(t, home, role+".confirmed", nil)
		grant(f.View().Groups[0].ID, other.ID, "in")
		fedOK(t, s.CreateTask(&store.Task{Title: "локальная", Prompt: "PRIVATE", Kind: "prompt", ChatID: 7}))
		fedFile(t, home, role+".ready", true)
		var id string
		waitFed(t, home, role+".rpc", &id)
		fedOK(t, f.Run(ctx, id))
		fedFile(t, home, role+".processed", true)
		waitFed(t, home, "done", nil)
	}
}
