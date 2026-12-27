package vaultv3

import (
	"bytes"
	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testSession(t *testing.T, ttl time.Duration) (*Session, vaultapproval.Operation) {
	t.Helper()
	p := []byte("synthetic")
	b, a, k, err := Create("s", p, []byte("fixture"))
	clear(k)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Unlock("s", a, b, p, ttl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Lock)
	return s, vaultapproval.Operation{SpaceID: "s", InitiatorID: "owner", TargetID: "test", OperationID: "view", SecretRef: "id", SecretVersion: "1"}
}
func TestLockAndExpiry(t *testing.T) {
	for _, mode := range []string{"lock", "switch", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ttl := time.Minute
			if mode == "timeout" {
				ttl = 100 * time.Millisecond
			}
			s, op := testSession(t, ttl)
			s.mu.Lock()
			buf, id := s.data, s.id
			s.mu.Unlock()
			token, err := s.authorize(op)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "lock":
				s.Lock()
				s.Lock()
			case "switch":
				other := op
				other.SpaceID = "other"
				if _, e := s.authorize(other); e == nil {
					t.Fatal("space")
				}
			case "timeout":
				end := time.Now().Add(3 * time.Second)
				for {
					s.mu.Lock()
					done := s.id == ""
					s.mu.Unlock()
					if done {
						break
					}
					if time.Now().After(end) {
						t.Fatal("timer")
					}
					time.Sleep(time.Millisecond)
				}
			}
			if !bytes.Equal(buf, make([]byte, len(buf))) {
				t.Fatal("not cleared")
			}
			if _, err := s.authorize(op); err == nil {
				t.Fatal("issued after lock")
			}
			op.SessionID = id
			if s.approvals.Consume(token, op) == nil {
				t.Fatal("not revoked")
			}
		})
	}
}
func TestSingleUse(t *testing.T) {
	s, op := testSession(t, time.Minute)
	token, err := s.authorize(op)
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			_ = s.use(token, op, func(data []byte) error {
				if string(data) == "fixture" {
					count.Add(1)
				}
				return nil
			})
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("wrong number of uses")
	}
}
