package vaultv3

import (
	"bytes"
	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
	"io"
	"sync"
	"testing"
	"time"
)

func TestDeskPipeLockAndEOF(t *testing.T) {
	var r sessionRegistry
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); r.watch(reader) }()
	defer reader.Close()
	defer writer.Close()
	open := func() *Session {
		s, err := r.attach(&Session{space: "synthetic", data: []byte("fixture")}, r.begin(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Lock)
		return s
	}
	one, two := open(), open()
	buf := one.data
	op := vaultapproval.Operation{SpaceID: "synthetic", InitiatorID: "owner", TargetID: "test", OperationID: "view", SecretRef: "id", SecretVersion: "1"}
	token, err := one.authorize(op)
	if err != nil {
		t.Fatal(err)
	}
	op.SessionID = one.id
	interrupted := r.begin()
	if _, err := writer.Write([]byte("L")); err != nil {
		t.Fatal(err)
	}
	// The unbuffered pipe accepts a second write only after processing the first.
	if _, err := writer.Write([]byte("L")); err != nil {
		t.Fatal(err)
	}
	if one.id != "" || two.id != "" || !bytes.Equal(buf, make([]byte, len(buf))) || one.approvals.Consume(token, op) == nil {
		t.Fatal("lock did not clear both sessions and revoke approval")
	}
	stale := []byte("interrupted unlock")
	if _, err := r.attach(&Session{data: stale}, interrupted, time.Minute); err == nil || !bytes.Equal(stale, make([]byte, len(stale))) {
		t.Fatal("accepted data decrypted during lock")
	}
	// Ensure the second event has been consumed before opening a fresh session.
	deadline := time.Now().Add(2 * time.Second)
	for r.begin().generation < 2 {
		if time.Now().After(deadline) {
			t.Fatal("missing second event")
		}
		time.Sleep(time.Millisecond)
	}
	three := open()
	writer.Close()
	<-done
	if three.id != "" || len(r.sessions) != 0 {
		t.Fatal("parent exit left active session")
	}
	if _, err := r.attach(&Session{data: []byte("fixture")}, r.begin(), time.Minute); err == nil {
		t.Fatal("unlocked after parent exit")
	}
}

func TestDeskLocksArchiveAndDirectSession(t *testing.T) {
	a := archive(t, t.TempDir())
	pass := []byte("synthetic")
	if err := a.Initialize(pass, []Record{{"id", Note, 1, []byte("fixture")}}, func([]byte) bool { return true }); err != nil {
		t.Fatal(err)
	}
	var l Lifecycle
	defer l.Lock()
	archiveSession, err := l.Open(a, pass, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	direct, _ := testSession(t, time.Minute)
	first, second := archiveSession.data, direct.data
	localSessions.revoke(false)
	for _, data := range [][]byte{first, second} {
		if len(data) == 0 || !bytes.Equal(data, make([]byte, len(data))) {
			t.Fatal("uncleared snapshot")
		}
	}
	if archiveSession.id != "" || direct.id != "" {
		t.Fatal("open after lock")
	}
}

func TestClockDiscontinuity(t *testing.T) {
	if discontinuity(time.Second, time.Second) || !discontinuity(time.Minute, time.Second) || !discontinuity(-time.Minute, time.Second) {
		t.Fatal("suspend or wall-clock correction not detected")
	}
}

func TestConcurrentSessionRevocation(t *testing.T) {
	var r sessionRegistry
	var wg sync.WaitGroup
	for range 32 {
		attempt := r.begin()
		wg.Go(func() { _, _ = r.attach(&Session{space: "test", data: []byte("example")}, attempt, time.Second) })
		wg.Go(func() { r.revoke(false) })
	}
	wg.Wait()
	r.revoke(true)
	if len(r.sessions) != 0 {
		t.Fatal("sessions survived shutdown")
	}
}
