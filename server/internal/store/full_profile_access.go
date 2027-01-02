package store

import (
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/google/uuid"
)

// FullProfileGrant is independent of permission to use the remote interface.
// A server database remains associated with the first confirmed full profile
// even after revocation, so retained records cannot be sent to another pair.
func (f *Federation) FullProfileGrant(peer string) string {
	binding := f.ProfileBinding(peer)
	if binding == "" || !f.ProfileAllowed(peer) {
		return ""
	}
	var token string
	_ = f.s.db.QueryRow("SELECT grant_token FROM federation_full_profile WHERE id=1 AND peer=? AND binding=?", peer, binding).Scan(&token)
	return token
}

func (f *Federation) SetFullProfileGrant(peer string, allow bool) error {
	if !validID(peer) {
		return ErrFederation
	}
	if !allow {
		_, err := f.s.db.Exec("UPDATE federation_full_profile SET grant_token='' WHERE id=1 AND peer=?", peer)
		return err
	}
	binding := f.ProfileBinding(peer)
	if binding == "" || !f.ProfileAllowed(peer) {
		return ErrFederation
	}
	// Repeating an active grant does not invalidate a running client.
	if !changed(f.s.db.Exec(`INSERT INTO federation_full_profile(id,peer,binding,grant_token) VALUES(1,?,?,?)
 ON CONFLICT(id) DO UPDATE SET grant_token=CASE WHEN grant_token='' THEN excluded.grant_token ELSE grant_token END
 WHERE peer=excluded.peer AND binding=excluded.binding AND returning_token=''`, peer, binding, uuid.NewString())) {
		return ErrFederation
	}
	return nil
}

// FullProfileReturned checks the durable receipt after an uncertain reply.
func (f *Federation) FullProfileReturned(peer, grant string) bool {
	binding := f.ProfileBinding(peer)
	if binding == "" || grant == "" || !f.ProfileAllowed(peer) {
		return false
	}
	var token string
	_ = f.s.db.QueryRow("SELECT returned_token FROM federation_full_profile WHERE id=1 AND peer=? AND binding=?", peer, binding).Scan(&token)
	return token == hash([]byte(grant))
}

func (f *Federation) FinishFullProfileReturn(peer, grant string) error {
	binding := f.ProfileBinding(peer)
	if binding == "" || grant == "" || !f.ProfileAllowed(peer) {
		return ErrFederation
	}
	if !changed(f.s.db.Exec(`UPDATE federation_full_profile SET grant_token='', returned_token=?, returning_token='', returning_digest='', returning_code='', returning_expected='', active_copy=0, ui_requires_regrant=1
 WHERE id=1 AND peer=? AND binding=? AND returning_token=?`, hash([]byte(grant)), peer, binding, hash([]byte(grant)))) {
		return ErrFederation
	}
	return nil
}

// FullProfileReturning freezes routed UI requests while cleanup is pending.
func (f *Federation) FullProfileReturning(peer string) bool {
	var pending bool
	_ = f.s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM federation_full_profile WHERE id=1 AND peer=? AND returning_token<>'')", peer).Scan(&pending)
	return pending
}

func (f *Federation) FullProfileReturnExpected(peer, grant, digest, code string) string {
	binding := f.ProfileBinding(peer)
	if binding == "" || grant == "" || !f.ProfileAllowed(peer) {
		return ""
	}
	var expected string
	_ = f.s.db.QueryRow(`SELECT returning_expected FROM federation_full_profile
 WHERE id=1 AND peer=? AND binding=? AND returning_token=? AND returning_digest=? AND returning_code=?`,
		peer, binding, hash([]byte(grant)), digest, code).Scan(&expected)
	if !secret.Encrypted(expected) {
		return ""
	}
	return f.s.Open(expected)
}

func (f *Federation) BeginFullProfileReturn(peer, grant, digest, code, expected string) error {
	binding := f.ProfileBinding(peer)
	if binding == "" || grant == "" || !f.ProfileAllowed(peer) {
		return ErrFederation
	}
	expected = f.s.Seal(expected)
	if !secret.Encrypted(expected) {
		return ErrFederation
	}
	if !changed(f.s.db.Exec(`UPDATE federation_full_profile SET returning_token=?, returning_digest=?, returning_code=?, returning_expected=?
 WHERE id=1 AND peer=? AND binding=? AND grant_token=? AND returning_token=''`, hash([]byte(grant)), digest, code, expected, peer, binding, grant)) {
		return ErrFederation
	}
	return nil
}

func (f *Federation) BindFullProfileWorkspace(peer, source, node, target string) error {
	binding := f.ProfileBinding(peer)
	workspace, err := f.s.FullProfileWorkspace()
	if err != nil || target != workspace || source == workspace || !transferWorkspaceID.MatchString(source) || !validID(node) || binding == "" {
		return ErrFederation
	}
	if !changed(f.s.db.Exec(`UPDATE federation_full_profile SET source_workspace=?,source_node=?,target_workspace=?,active_copy=1
 WHERE id=1 AND peer=? AND binding=? AND grant_token<>'' AND returning_token=''
 AND (source_workspace='' OR (source_workspace=? AND source_node=? AND target_workspace=?))`,
		source, node, target, peer, binding, source, node, target)) {
		return ErrFederation
	}
	return nil
}

func (f *Federation) FullProfileWorkspaceBound(peer, source, node, target string) bool {
	binding := f.ProfileBinding(peer)
	workspace, err := f.s.FullProfileWorkspace()
	if err != nil || target != workspace || !transferWorkspaceID.MatchString(source) || !validID(node) || binding == "" {
		return false
	}
	var bound bool
	_ = f.s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM federation_full_profile WHERE id=1 AND peer=? AND binding=?
 AND source_workspace=? AND source_node=? AND target_workspace=?)`, peer, binding, source, node, target).Scan(&bound)
	return bound
}

// FullProfileUIAvailable keeps a workspace's transferred records within its
// bound pair even if the transfer grant was revoked while a copy remains.
func (f *Federation) FullProfileUIAvailable(peer string) bool {
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return false
	}
	var available bool
	err := f.s.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM federation_full_profile
 WHERE id=1 AND ((active_copy=1 AND (peer<>? OR binding<>?)) OR (ui_requires_regrant=1 AND peer=?)))`, peer, binding, peer).Scan(&available)
	return err == nil && available
}

func (f *Federation) FullProfileUIRequiresRegrant(peer string) bool {
	var explicit bool
	_ = f.s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM federation_full_profile WHERE id=1 AND peer=? AND ui_requires_regrant=1)", peer).Scan(&explicit)
	return explicit
}
