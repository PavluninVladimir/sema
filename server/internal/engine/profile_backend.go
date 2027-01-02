package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const profileBackendPeer = "profile.backend_peer"

var ErrProfileUnavailable = errors.New("Сервер профиля недоступен. Проверьте связь и разрешение в настройках сервера")

type profileBackend struct {
	memorySendMu sync.Mutex
	mu           sync.Mutex
	epoch        uint64
	active       string
	wake         chan struct{}
	pause        context.CancelFunc
	local        context.Context
}

func (e *Engine) SelectedProfilePeer() string {
	if e.store == nil || !e.store.IsSourceDesk() {
		return ""
	}
	return e.store.Setting(profileBackendPeer, "")
}

func (e *Engine) RemoteProfilePeer() string {
	e.profileBackend.mu.Lock()
	peer := e.profileBackend.active
	e.profileBackend.mu.Unlock()
	if peer != "" && (e.protectedProfile() || e.Federation().ProfileBinding(peer) == "" || !e.Federation().ProfilePeerOnline(peer)) {
		e.ProfileConnectionFailed(peer)
		return ""
	}
	return peer
}

func (e *Engine) ProfileAccessAllowed(peer string) bool {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	return e.profilePolicyAllowsAccess() && e.Federation().ProfileAllowed(peer) && e.Federation().FullProfileUIAvailable(peer) && !e.Federation().FullProfileReturning(peer)
}

func (e *Engine) profilePolicyAllowsAccess() bool {
	return e.store != nil && !e.store.IsSourceDesk() && !e.NeedsBinding() && !e.protectedProfile()
}

func (e *Engine) AllowProfile(peer string, allow bool) error {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if e.store == nil || e.store.IsSourceDesk() || allow && !e.profilePolicyAllowsAccess() {
		return store.ErrFederation
	}
	if !allow {
		if err := e.Federation().SetFullProfileGrant(peer, false); err != nil {
			return err
		}
	}
	if err := e.Federation().SetProfileAccess(peer, allow); err != nil {
		return err
	}
	e.live.changed("settings:agents", "settings:devices")
	return nil
}

// SelectProfile verifies the server before changing the saved selection.
func (e *Engine) SelectProfile(ctx context.Context, peer string) error {
	if e.store == nil || !e.store.IsSourceDesk() {
		return store.ErrFederation
	}
	if state := e.fullProfileState(); state.Grant != "" {
		if peer == "" {
			return e.returnFullProfile(ctx)
		}
		if peer != state.Peer {
			return errors.New("Сначала завершите возврат профиля с текущего сервера")
		}
	}
	backend := &e.profileBackend
	backend.mu.Lock()
	backend.epoch++
	epoch := backend.epoch
	if peer == "" {
		defer backend.mu.Unlock()
		if err := e.disableFullProfileLocked(); err != nil {
			return err
		}
		if err := e.store.SetSetting(profileBackendPeer, ""); err != nil {
			return err
		}
		e.setActiveProfileLocked("")
		return nil
	}
	backend.mu.Unlock()

	status, err := e.probeProfile(ctx, peer)
	if err != nil {
		return err
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if epoch != backend.epoch || ctx.Err() != nil {
		return ErrProfileUnavailable
	}
	if peer != e.SelectedProfilePeer() {
		if err := e.disableFullProfileLocked(); err != nil {
			return err
		}
	}
	if err = e.store.SetSetting(profileBackendPeer, peer); err != nil {
		return err
	}
	e.setActiveProfileLocked(peer)
	if e.fullProfileState().Grant == "" {
		e.syncProfileSettings(peer, status)
	}
	return nil
}

// ProfileConnectionFailed keeps the selection so a later successful probe
// can restore it. The caller must report the original request's error.
func (e *Engine) ProfileConnectionFailed(peer string) {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if peer != "" && peer == e.profileBackend.active {
		e.profileBackend.epoch++
		e.setActiveProfileLocked("")
	}
}

func (e *Engine) setActiveProfileLocked(peer string) {
	b := &e.profileBackend
	if b.active == peer {
		return
	}
	b.active = peer
	if peer != "" && b.pause != nil {
		b.pause()
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
	e.live.changed("chats", "tasks", "inbox", "settings:agents", "settings:devices")
	e.PushNotifyCount()
}

func (e *Engine) profileWorkersPaused() bool {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	return e.profileBackend.active != ""
}

func (e *Engine) localProfileContext() context.Context {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if e.profileBackend.active != "" {
		return nil
	}
	if e.profileBackend.local != nil {
		return e.profileBackend.local
	}
	return context.Background()
}

func (e *Engine) runProfileWorkers(ctx context.Context) {
	b := &e.profileBackend
	b.mu.Lock()
	b.wake = make(chan struct{}, 1)
	b.mu.Unlock()
	for ctx.Err() == nil {
		b.mu.Lock()
		if b.active != "" {
			b.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-b.wake:
			}
			continue
		}
		local, cancel := context.WithCancel(ctx)
		b.pause = cancel
		b.local = local
		b.mu.Unlock()
		e.runLocalProfileWorkers(local)
		cancel()
		b.mu.Lock()
		b.pause = nil
		b.local = nil
		b.mu.Unlock()
	}
}

func (e *Engine) runProfileMonitor(ctx context.Context) {
	if !e.store.IsSourceDesk() {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.checkSelectedProfile(ctx)
			if peer := e.RemoteProfilePeer(); peer != "" && e.AgentAllowed(desktopNotifyAgent, CanNotify) && e.AgentOnline(desktopNotifyAgent) {
				if _, changed := e.refreshDeskNotifyCount(ctx, peer); changed {
					e.PushNotifyCount()
				}
			}
		}
	}
}

func (e *Engine) checkSelectedProfile(ctx context.Context) {
	b := &e.profileBackend
	b.mu.Lock()
	peer := e.SelectedProfilePeer()
	epoch := b.epoch
	b.mu.Unlock()
	if peer == "" {
		return
	}
	status, err := e.probeProfile(ctx, peer)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.epoch != epoch || e.SelectedProfilePeer() != peer || ctx.Err() != nil {
		return
	}
	if err != nil || e.fullProfileState().ReturnDigest != "" {
		e.setActiveProfileLocked("")
		return
	}
	e.setActiveProfileLocked(peer)
	if e.fullProfileState().Grant == "" {
		e.syncProfileSettings(peer, status)
	}
}
