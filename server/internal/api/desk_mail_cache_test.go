package api

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskMailCache(t *testing.T) {
	var cache deskMailCache
	cfg := &store.MailConf{Username: "client@example.org", Host: "imap.example.org"}
	key := deskMailKey{source: deskMailboxKey("Work", cfg), folder: "Inbox", limit: 50}
	var calls atomic.Int32
	hold := make(chan struct{})
	load := func() (deskMailValue, error) {
		calls.Add(1)
		<-hold
		return deskMailValue{validity: 42}, nil
	}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			v, err := cache.read(key, load)
			if v.validity != 42 || err != nil {
				t.Errorf("%v %v", v.validity, err)
			}
		})
	}
	close(hold)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate reads", calls.Load())
	}
	for _, different := range []deskMailKey{
		{source: deskMailboxKey("Personal", cfg), folder: key.folder, limit: 50},
		{source: key.source, folder: "Archive", limit: 50},
		{source: key.source, folder: key.folder, limit: 100},
		{source: key.source, folder: key.folder, uid: 1, validity: 42},
		{source: key.source, folder: key.folder, uid: 1, validity: 43},
	} {
		cache.read(different, load)
	}
	cfg.Password = "synthetic-new"
	changed := key
	changed.source = deskMailboxKey("Work", cfg)
	cache.read(changed, load)
	if calls.Load() != 7 {
		t.Fatalf("shared entries: %d", calls.Load())
	}
	cache.forget("Work", key.folder)
	if len(cache.items) != 2 {
		t.Fatal("reset crossed mailbox or folder", len(cache.items))
	}
	cache.forget("Work", "")
	if len(cache.items) != 1 {
		t.Fatal("stale destination after move")
	}
	for i := range 80 {
		other := key
		other.folder = fmt.Sprint(i)
		cache.read(other, load)
	}
	if len(cache.items) != deskMailSlots || cache.bytes > deskMailBytes {
		t.Fatal("unbounded cache")
	}
	cache.read(key, func() (deskMailValue, error) {
		return deskMailValue{letter: mail.FolderMessage{Body: mail.RichBody{Text: string(make([]byte, deskMailBytes))}}}, nil
	})
	if _, ok := cache.items[key]; ok {
		t.Fatal("oversize letter retained")
	}
}

func TestDeskMailCacheBackground(t *testing.T) {
	var c deskMailCache
	key := deskMailKey{source: deskSourceKey{name: "A"}, folder: "INBOX", limit: 50}
	first, err := c.read(key, func() (deskMailValue, error) { return deskMailValue{validity: 50}, nil })
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(problem error) {
		t.Helper()
		c.mu.Lock()
		c.items[key].next = time.Time{}
		c.mu.Unlock()
		hold := make(chan struct{})
		timer := time.AfterFunc(2*time.Second, func() { close(hold) })
		v, err := c.read(key, func() (deskMailValue, error) { <-hold; return deskMailValue{}, problem })
		if !timer.Stop() {
			t.Fatal("refresh blocked on the network")
		}
		c.mu.Lock()
		done := c.items[key].ready
		c.mu.Unlock()
		close(hold)
		<-done
		if err != nil || v.loaded != first.loaded {
			t.Fatal("no immediate cached value")
		}
	}
	unexpected := func() (deskMailValue, error) { panic("unexpected network request") }
	refresh(io.ErrUnexpectedEOF)
	if got, err := c.read(key, unexpected); err != nil || !got.stale || got.validity != 50 {
		t.Fatal("no offline copy", err)
	}
	refresh(ews.ErrLoginRefused)
	if got, err := c.read(key, unexpected); err == nil || !got.loaded.IsZero() {
		t.Fatal("reused data after authentication failure")
	}
}

func TestDeskMailCacheDiscardsLateResult(t *testing.T) {
	var c deskMailCache
	key := deskMailKey{source: deskSourceKey{name: "A"}, folder: "INBOX", limit: 50}
	start, end, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := c.read(key, func() (deskMailValue, error) { close(start); <-end; return deskMailValue{validity: 4}, nil })
		result <- err
	}()
	<-start
	c.forget("A", "INBOX")
	c.read(key, func() (deskMailValue, error) { return deskMailValue{validity: 5}, nil })
	close(end)
	if <-result == nil || c.items[key].value.validity != 5 {
		t.Fatal("obsolete response won")
	}
}
