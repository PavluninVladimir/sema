package engine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/ca"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// SEMA_AGENT_TEST_BINARY — абсолютный путь к локальной сборке go test -c ./cmd/semaagent.
func TestDevelopmentAgentWire(t *testing.T) {
	bin := os.Getenv("SEMA_AGENT_TEST_BINARY")
	if bin == "" {
		t.Skip("нужна тестовая сборка Sema Agent")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("нужен абсолютный путь")
	}
	home := t.TempDir()
	project := filepath.Join(home, "project")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var engines []*Engine
	var ids []int64
	var roots []string
	for _, dir := range []string{home, filepath.Join(home, "semas", "desk.test"), filepath.Join(home, "semas", "other.test")} {
		e, st := newTestEngine(t, "модель", &fakeProvider{answer: "ok"})
		engines = append(engines, e)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close()
		if err = st.SetSetting("agents.listen", addr); err != nil {
			t.Fatal(err)
		}
		code, err := e.NewInvite("machine", RoleResident)
		if err != nil {
			t.Fatal(err)
		}
		key, pub, err := ca.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		cert, root, _, err := e.Enroll(code, pub, []string{CanMemory})
		if err != nil {
			t.Fatal(err)
		}
		if err = e.AllowAgent("machine", CanMemory, true); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, fmt.Sprintf("%x", sha256.Sum256([]byte(root))))
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"root.pem": root, "cert.pem": cert, "key.pem": key, "name": "machine", "sema.json": fmt.Sprintf(`{"провод":%q}`, addr)} {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
		id := e.ExternalOrigin("Codex", project).Consumer.ID
		ids = append(ids, id)
		if err = st.SetConsumerAreas(id, []string{"код"}); err != nil {
			t.Fatal(err)
		}
		area := &store.MemoryArea{Name: "код", Title: "Код", Outbound: true, Confirm: "ask"}
		if err = st.SaveMemoryArea(area); err != nil {
			t.Fatal(err)
		}
		go func() { _ = e.ServeAgents(ctx) }()
	}
	for i, e := range engines[:2] {
		if err := e.store.SaveSetting(DevelopmentEnabled, "true"); err != nil {
			t.Fatal(err)
		}
		rule := DevelopmentRule{Agent: "machine", Path: project, Client: "Codex", Peer: roots[1-i], Process: true, Export: true, Import: true}
		if err := e.ChangeDevelopmentRule(&rule, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, phase := range []string{"desk", "retry", "server", "catchup", "open", "pinned", "end"} {
		cmd := exec.CommandContext(ctx, bin, "-test.run=^TestDevelopmentPeer$", "-test.v")
		cmd.Env = append(os.Environ(), "SEMA_WIRE_FIXTURE="+home, "SEMA_WIRE_PHASE="+phase)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestDevelopmentPeer") {
			t.Fatalf("%s: %v %s", phase, err, out)
		}
		if phase == "open" || phase == "pinned" || phase == "end" {
			if s := engines[1].store.OpenMemorySession(ids[1]); (s == nil) != (phase == "end") {
				t.Fatal("неверное состояние сессии Desk", phase)
			}
			if phase == "pinned" {
				for i, e := range engines {
					if s := e.store.OpenMemorySession(ids[i]); s != nil && strings.Contains(s.Summary, "session-note") {
						t.Fatal("сменился исполнитель", i)
					}
				}
			}
			if phase == "end" {
				s := engines[1].store.LastMemorySession(ids[1])
				if s == nil || strings.Count(s.Summary, "session-note") != 1 {
					t.Fatal("заметка не попала в закрытую сессию", s)
				}
			}
			continue
		}
		for i, e := range engines {
			s := e.store.OpenMemorySession(ids[i])
			if i == 2 {
				if s != nil {
					t.Fatal("данные ушли в чужое пространство")
				}
				continue
			}
			if phase == "desk" && i == 0 {
				if s != nil {
					t.Fatal("сервер был недоступен")
				}
				continue
			}
			if s == nil || strings.Count(s.Summary, "first-note") != 1 {
				t.Fatalf("%s узел %d: %#v", phase, i, s)
			}
			if strings.HasPrefix(s.Summary, "[импорт") != (i == 0) {
				t.Fatal("неверный источник", s.Summary)
			}
			want := 0
			if phase == "catchup" || phase == "server" && i == 0 {
				want = 1
			}
			if strings.Count(s.Summary, "second-note") != want {
				t.Fatalf("%s узел %d: %s", phase, i, s.Summary)
			}
		}
	}
}
