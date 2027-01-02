package engine

import (
	"context"
	"sync"
	"time"
)

const desktopNotifyAgent = "Mac-Desktop"
const deskNotifyRefresh = 30 * time.Second

type deskNotifyCount struct {
	mu    sync.Mutex
	fetch func(context.Context, string) (int, error)
	peer  string
	at    time.Time
	value int
}

func (e *Engine) SetDeskNotifyCount(fetch func(context.Context, string) (int, error)) {
	e.deskNotifyCount.mu.Lock()
	defer e.deskNotifyCount.mu.Unlock()
	e.deskNotifyCount.fetch = fetch
}

func (e *Engine) notifyCountFor(ctx context.Context, agent string) int {
	if agent != desktopNotifyAgent || !e.store.IsSourceDesk() {
		return e.NotifyCounter()
	}
	peer := e.RemoteProfilePeer()
	if peer == "" {
		n, _ := e.store.DeskOpenAlertCount()
		return n
	}
	n, _ := e.refreshDeskNotifyCount(ctx, peer)
	return n
}

func (e *Engine) refreshDeskNotifyCount(ctx context.Context, peer string) (int, bool) {
	cache := &e.deskNotifyCount
	cache.mu.Lock()
	if cache.peer != peer {
		cache.peer, cache.value, cache.at = peer, 0, time.Time{}
	}
	at := time.Now()
	if cache.fetch == nil || at.Sub(cache.at) < deskNotifyRefresh {
		n := cache.value
		cache.mu.Unlock()
		return n, false
	}
	cache.at = at
	fetch := cache.fetch
	cache.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	n, err := fetch(ctx, peer)

	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.peer != peer || !cache.at.Equal(at) {
		return 0, false
	}
	if err != nil {
		return cache.value, false
	}
	changed := cache.value != n
	cache.value = n
	return n, changed
}
