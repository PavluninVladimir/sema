package engine

import (
	"encoding/json"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (e *Engine) applyFullProfileOwnedGroup(peer, binding, group, base string, data json.RawMessage) error {
	if !fullProfileModelGroup(group) {
		return e.store.ApplyOwnedFullProfileGroup(peer, binding, group, base, data, e.FilesDir())
	}
	return e.applyFullProfileModelGroup(group, base, data, func(changes []store.SettingChange, keys map[string]string, vacant []string) error {
		return e.store.CommitModelSettingsForFullProfile(changes, keys, vacant, peer, binding, group)
	})
}

func (e *Engine) verifyFullProfileOwnedCleanup(peer, binding string, expected map[string]string) error {
	return e.store.VerifyOwnedFullProfileCleanup(peer, binding, expected, e.FilesDir())
}

func (e *Engine) cleanupFullProfileOwned(peer, binding string, expected map[string]string) error {
	return e.store.CleanupOwnedFullProfile(peer, binding, expected, e.FilesDir())
}

func (e *Engine) fullProfilePersonalProof() (map[string]string, error) {
	return e.store.FullProfilePersonalProof()
}
