package store

import (
	"encoding/json"
	"slices"
)

// ProfileBinding belongs to the confirmed pair and the current local root.
// Replacing the local agent root invalidates older grants.
func (f *Federation) ProfileBinding(peer string) string {
	binding := f.MailBinding(peer)
	if binding == "" {
		return ""
	}
	node, err := f.Identity()
	root, ok := f.s.SecretValue("agents:root-cert")
	if err != nil || !ok || root == "" || node.Address != hash([]byte(root)) {
		return ""
	}
	return hash([]byte("profile-binding/" + binding + "/" + node.Address))
}

func (f *Federation) ProfilePeerOnline(peer string) bool {
	p, err := f.peer(peer)
	return err == nil && f.Relay != nil && (f.Online == nil || f.Online(p.Agent))
}

func (f *Federation) ProfileAllowed(peer string) bool {
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return false
	}
	var saved string
	err := f.s.db.QueryRow("SELECT binding FROM federation_profile_access WHERE peer=?", peer).Scan(&saved)
	return err == nil && saved == binding
}

// ProfileAccessGranted reports stored grants independently of the live link.
func (f *Federation) ProfileAccessGranted(peer string) bool {
	var granted bool
	err := f.s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM federation_profile_access WHERE peer=?)", peer).Scan(&granted)
	return err == nil && granted
}

func (f *Federation) SetProfileAccess(peer string, allow bool) error {
	if !validID(peer) {
		return ErrFederation
	}
	if !allow {
		_, err := f.s.db.Exec("DELETE FROM federation_profile_access WHERE peer=?", peer)
		return err
	}
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return ErrFederation
	}
	tx, err := f.s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO federation_profile_access(peer,binding) VALUES (?,?)
 ON CONFLICT(peer) DO UPDATE SET binding=excluded.binding`, peer, binding); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE federation_full_profile SET ui_requires_regrant=0 WHERE id=1 AND peer=? AND binding=?", peer, binding); err != nil {
		return err
	}
	return tx.Commit()
}

// ProfileMailPreferences contains the settings that can follow a transferred
// Gmail mailbox without modifying its credentials or loading route.
type ProfileMailPreferences struct {
	Mode, SyncMode string
	SyncMinutes    int
}

func (s *Store) SyncProfileMailPreferences(peer string, mail map[string]ProfileMailPreferences) error {
	if len(mail) == 0 || !s.IsSourceDesk() {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var raw string
	if err := tx.QueryRow("SELECT COALESCE((SELECT value FROM settings WHERE key=?),'{}')", mailConfKey).Scan(&raw); err != nil {
		return err
	}
	all := map[string]*MailConf{}
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return err
	}
	changed := false
	for account, p := range mail {
		if !slices.Contains([]string{"", ModeReadOnly, ModeTidy}, p.Mode) ||
			!slices.Contains([]string{"", "auto", "timer"}, p.SyncMode) ||
			!slices.Contains([]int{0, 1, 2, 5, 10, 15, 30, 60}, p.SyncMinutes) {
			continue
		}
		var bound bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mail_control c JOIN federation_nodes n ON c.peer=n.id
 WHERE c.account=? AND c.peer=? AND c.grant_side=0 AND c.binding=n.token
 AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1)`, account, peer).Scan(&bound)
		if err != nil {
			return err
		}
		if !bound {
			continue
		}
		c := all[account]
		if c == nil {
			c = &MailConf{}
			all[account] = c
		}
		if c.Mode != p.Mode || c.SyncMode != p.SyncMode || c.SyncMinutes != p.SyncMinutes {
			c.Mode, c.SyncMode, c.SyncMinutes = p.Mode, p.SyncMode, p.SyncMinutes
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	changes := []SettingChange{{Key: mailConfKey, Before: raw, After: string(data)}}
	if err = s.commitSettingChanges(tx, changes, nil); err != nil {
		return err
	}
	s.touch("settings:mail", ScreenInbox)
	return nil
}
