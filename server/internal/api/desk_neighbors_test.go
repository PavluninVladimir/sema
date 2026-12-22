package api

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
)

func TestDeskLetterLookahead(t *testing.T) {
	var c deskMailCache
	page := deskMailKey{source: deskSourceKey{name: "Office"}, folder: "INBOX", limit: 50}
	entry := func(id uint32, order int64) mail.FolderEntry {
		return mail.FolderEntry{Fetched: mail.Fetched{UID: id, Date: time.Unix(order, 0)}}
	}
	list := []mail.FolderEntry{entry(3, 1), entry(51, 4), entry(22, 2), entry(7, 3)}
	_, _ = c.read(page, func() (deskMailValue, error) { return deskMailValue{validity: 8, entries: list}, nil })
	key := deskMailKey{source: page.source, folder: page.folder, validity: 8, uid: 7}
	var calls atomic.Int32
	hold := make(chan struct{})
	defer func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	}()
	read := func(k deskMailKey) (deskMailValue, error) {
		calls.Add(1)
		<-hold
		return deskMailValue{letter: mail.FolderMessage{FolderEntry: entry(k.uid, 3), Body: mail.RichBody{Text: fmt.Sprint(k.uid)}}}, nil
	}
	_, _ = c.read(key, func() (deskMailValue, error) { return deskMailValue{}, nil })
	for range 20 {
		c.warmNeighbors(key, read)
	}
	if list[0].UID != 3 {
		t.Fatal("mutated shared header order")
	}
	next := key
	next.uid = 22
	prev := key
	prev.uid = 51
	c.mu.Lock()
	if c.warming != 2 || c.items[next] == nil || c.items[prev] == nil {
		c.mu.Unlock()
		t.Fatal("not the two nearest letters")
	}
	ready, other := c.items[next].ready, c.items[prev].ready
	c.mu.Unlock()
	close(hold)
	<-ready
	<-other
	for range 100 {
		v, err := c.read(next, func() (deskMailValue, error) { t.Error("duplicate request"); return deskMailValue{}, nil })
		if err != nil || v.letter.Body.Text != "22" || v.letter.Seen {
			t.Fatal("wrong letter", err)
		}
	}
	c.warmNeighbors(key, read)
	c.mu.Lock()
	defer c.mu.Unlock()
	if calls.Load() != 2 || len(c.items) != 4 {
		t.Fatal("poll repeated read or fetched more neighbors", calls.Load())
	}
}

func TestDeskWarmLetterInvalidation(t *testing.T) {
	var c deskMailCache
	page := deskMailKey{source: deskSourceKey{name: "A"}, folder: "INBOX", limit: 50}
	_, _ = c.read(page, func() (deskMailValue, error) {
		return deskMailValue{validity: 9, entries: []mail.FolderEntry{{Fetched: mail.Fetched{UID: 11}}, {Fetched: mail.Fetched{UID: 15}}}}, nil
	})
	k := deskMailKey{source: page.source, folder: page.folder, uid: 11, validity: 9}
	_, _ = c.read(k, func() (deskMailValue, error) { return deskMailValue{}, nil })
	hold := make(chan struct{})
	defer func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	}()
	c.warmNeighbors(k, func(k deskMailKey) (deskMailValue, error) {
		<-hold
		return deskMailValue{letter: mail.FolderMessage{Body: mail.RichBody{Text: "obsolete"}}}, nil
	})
	k.uid = 15
	c.mu.Lock()
	row := c.items[k]
	if row == nil {
		c.mu.Unlock()
		t.Fatal("no pending read")
	}
	done := row.ready
	c.mu.Unlock()
	c.forget("A", "INBOX")
	close(hold)
	<-done
	fresh, err := c.read(k, func() (deskMailValue, error) {
		return deskMailValue{letter: mail.FolderMessage{Body: mail.RichBody{Text: "fresh"}}}, nil
	})
	if err != nil || fresh.letter.Body.Text != "fresh" {
		t.Fatal("forgotten letter returned", err)
	}
}
