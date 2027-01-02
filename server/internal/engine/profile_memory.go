package engine

import "github.com/PavluninVladimir/sema/server/internal/store"

func (e *Engine) SetProfileCodeMemory(peer, area string, allow bool) error {
	e.fullProfile.applyMu.Lock()
	defer e.fullProfile.applyMu.Unlock()
	if e.store == nil || e.store.IsSourceDesk() || allow && !e.ProfileAccessAllowed(peer) {
		return store.ErrFederation
	}
	if err := e.Federation().SetProfileCodeMemory(peer, area, allow); err != nil {
		return err
	}
	if !allow {
		e.profileStream.discard(peer)
	}
	return nil
}
