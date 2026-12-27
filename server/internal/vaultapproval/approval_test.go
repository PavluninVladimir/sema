package vaultapproval

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testOperation() Operation {
	return Operation{"space", "actor", "host", "restart", "db", "ref", "1", "session"}
}
func issue(t *testing.T, s *Store, op Operation) string {
	t.Helper()
	id, err := s.Issue(op, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func TestExactOperation(t *testing.T) {
	s := New()
	op := testOperation()
	for i := range reflect.TypeOf(op).NumField() {
		changed := op
		reflect.ValueOf(&changed).Elem().Field(i).SetString("different")
		id := issue(t, s, op)
		if s.Consume(id, changed) != ErrDenied || s.Consume(id, op) != ErrDenied {
			t.Fatal(reflect.TypeOf(op).Field(i).Name)
		}
	}
	for _, ttl := range []time.Duration{-1, 0, MaxTTL + 1} {
		if _, err := s.Issue(op, ttl); err != ErrInvalidRequest {
			t.Fatal(ttl)
		}
	}
	if _, err := s.Issue(Operation{}, MaxTTL); err != ErrInvalidRequest {
		t.Fatal("empty operation")
	}
}
func TestConcurrentConsume(t *testing.T) {
	s := New()
	op := testOperation()
	id := issue(t, s, op)
	var successes atomic.Int32
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		group.Go(func() {
			<-start
			if s.Consume(id, op) == nil {
				successes.Add(1)
			}
		})
	}
	close(start)
	group.Wait()
	if successes.Load() != 1 || s.Consume(id, op) != ErrDenied {
		t.Fatal("approval must be single-use")
	}
}
func TestRevocationAndExpiry(t *testing.T) {
	s := New()
	now := time.Now()
	s.now = func() time.Time { return now }
	op := testOperation()
	other := op
	other.SessionID = "another"
	revoked, active, expired := issue(t, s, op), issue(t, s, other), issue(t, s, other)
	s.RevokeSession(op.SessionID)
	if s.Consume(revoked, op) != ErrDenied {
		t.Fatal("revocation")
	}
	now = now.Add(MaxTTL - time.Nanosecond)
	if err := s.Consume(active, other); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Nanosecond)
	if s.Consume(expired, other) != ErrDenied {
		t.Fatal("expiry")
	}
}
