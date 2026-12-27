package engine

import (
	"context"
	"encoding/json"
	v "github.com/PavluninVladimir/sema/server/internal/vaultv3"
	"net"
	"strings"
	"testing"
	"time"
)

func TestVaultChannel(t *testing.T) {
	for _, answer := range []string{"allow", "deny", "allow forged", "lock", "eof", "cancel"} {
		t.Run(answer, func(t *testing.T) {
			c, desk := net.Pipe()
			defer desk.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			d := &vaultChannel{conn: c}
			done := make(chan struct{})
			go func() { d.listen(ctx); close(done) }()
			b := vaultBinding{"host", "127.0.0.1:22", "demo", "SHA256:test", "demo.service", "space", "owner", "private-ref", 1}
			p := v.Prompt{Request: v.Request{Action: v.RestartService, Target: b.Host, Ref: b.Ref}, Space: b.Space, Owner: b.Owner, Version: b.Version}
			ok := make(chan bool, 1)
			go func() { ok <- d.confirm(ctx, p, b) }()
			var msg map[string]string
			if json.NewDecoder(desk).Decode(&msg) != nil || msg["id"] == "" || len(msg) != 8 || msg["unit"] != b.Unit {
				t.Fatal("request")
			}
			for _, value := range msg {
				if strings.Contains(value, b.Ref) {
					t.Fatal("secret metadata")
				}
			}
			switch answer {
			case "eof":
				desk.Close()
			case "cancel":
				cancel()
			default:
				line := answer
				if answer == "allow" || answer == "deny" {
					line += " " + msg["id"]
				}
				desk.Write([]byte(line + "\n"))
			}
			if <-ok != (answer == "allow") {
				t.Fatal("response")
			}
			if answer == "allow" {
				desk.Write([]byte("allow " + msg["id"] + "\n"))
			} else {
				desk.Close()
			}
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Fatal("socket still open")
			}
		})
	}
}

func TestVaultChannelOwnership(t *testing.T) {
	a, err := v.NewArchive(t.TempDir()+"/data", t.TempDir()+"/trust", "s")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pass := []byte("synthetic")
	if err = a.Initialize(pass, []v.Record{{ID: "id", Kind: v.Password, Version: 1, Value: []byte("fixture")}}, func([]byte) bool { return true }); err != nil {
		t.Fatal(err)
	}
	d := &vaultChannel{}
	s, err := d.life.Open(a, pass, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Lock()
	var other v.Lifecycle
	if !d.life.Owns(s) || other.Owns(s) {
		t.Fatal("ownership")
	}
	d.lock(false)
	if d.life.Owns(s) || d.life.Owns(nil) {
		t.Fatal("locked")
	}
}
