package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	ProfileMemoryCopyOperation = "profile.memory.copy"
	ProfileMemoryCopyItems     = 50
)

// FolderMemoryCopyArea is a separate grant key, so configuring a folder does
// not grant, replace or broaden an existing area-wide copy.
func FolderMemoryCopyArea(digest, area string) string {
	if !ValidMemoryFolderDigest(digest) || !IsProfileCodeMemoryArea(area) {
		return ""
	}
	return "folder:" + digest + ":" + area
}

func ValidMemoryFolderDigest(digest string) bool {
	return validHash(digest)
}

func ParseFolderMemoryCopyArea(scope string) (digest, area string, ok bool) {
	suffix, folder := strings.CutPrefix(scope, "folder:")
	digest, area, separator := strings.Cut(suffix, ":")
	return digest, area, folder && separator && FolderMemoryCopyArea(digest, area) == scope
}

type ProfileMemoryCopyItem struct {
	Text    string
	Expires string
}

type ProfileMemoryReceiveScope struct {
	Revision, Digest string
}

type ProfileMemorySendArea struct {
	Peer, Area, Binding string
	Sequence            int64
	Enabled, Pending    bool
}

const profileMemoryReplicaSchema = `
CREATE TABLE IF NOT EXISTS federation_profile_memory_receive (
	peer TEXT NOT NULL, area TEXT NOT NULL, binding TEXT NOT NULL, revision TEXT NOT NULL,
	sequence INTEGER NOT NULL DEFAULT 0, items TEXT NOT NULL DEFAULT '[]', digest TEXT NOT NULL DEFAULT '', PRIMARY KEY(peer,area)
);
DROP TRIGGER IF EXISTS profile_memory_receive_revoke;
CREATE TRIGGER profile_memory_receive_revoke AFTER DELETE ON federation_profile_access
	BEGIN DELETE FROM federation_profile_memory_receive WHERE peer=OLD.peer AND area NOT LIKE 'folder:%'; END;
DROP TRIGGER IF EXISTS profile_memory_receive_rebind;
CREATE TRIGGER profile_memory_receive_rebind AFTER UPDATE OF binding ON federation_profile_access
	WHEN NEW.binding<>OLD.binding BEGIN DELETE FROM federation_profile_memory_receive WHERE peer=OLD.peer AND area NOT LIKE 'folder:%'; END;
CREATE TABLE IF NOT EXISTS federation_profile_memory_send (
	peer TEXT NOT NULL, area TEXT NOT NULL, binding TEXT NOT NULL, sequence INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL, pending INTEGER NOT NULL DEFAULT 1, PRIMARY KEY(peer,area)
);
DROP TRIGGER IF EXISTS profile_memory_send_switch_peer;
CREATE TRIGGER profile_memory_send_switch_peer AFTER UPDATE OF value ON settings
	WHEN OLD.key='profile.backend_peer' AND NEW.value<>OLD.value
	BEGIN UPDATE federation_profile_memory_send SET enabled=0,pending=1 WHERE peer=OLD.value AND enabled=1 AND area NOT LIKE 'folder:%'; END;
DROP TRIGGER IF EXISTS profile_memory_send_clear_peer;
CREATE TRIGGER profile_memory_send_clear_peer AFTER DELETE ON settings
	WHEN OLD.key='profile.backend_peer'
	BEGIN UPDATE federation_profile_memory_send SET enabled=0,pending=1 WHERE peer=OLD.value AND enabled=1 AND area NOT LIKE 'folder:%'; END;
`

func (f *Federation) SetProfileMemoryReceive(peer, area string, allow bool) error {
	_, _, folder := ParseFolderMemoryCopyArea(area)
	if !validID(peer) || !folder && (f.s.IsSourceDesk() || !IsProfileCodeMemoryArea(area)) {
		return ErrFederation
	}
	if !allow {
		_, err := f.s.db.Exec("DELETE FROM federation_profile_memory_receive WHERE peer=? AND area=?", peer, area)
		return err
	}
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return ErrFederation
	}
	if folder {
		_, err := f.s.db.Exec(`
			INSERT INTO federation_profile_memory_receive(peer,area,binding,revision) VALUES(?,?,?,?)
			ON CONFLICT(peer,area) DO UPDATE SET binding=excluded.binding,revision=excluded.revision,
				sequence=0, items='[]',digest='' WHERE binding<>excluded.binding`, peer, area, binding, uuid.NewString())
		return err
	}
	result, err := f.s.db.Exec(`
		INSERT INTO federation_profile_memory_receive(peer,area,binding,revision)
		SELECT peer, ?, binding, ? FROM federation_profile_access WHERE peer=? AND binding=?
		ON CONFLICT(peer,area) DO UPDATE SET revision=revision`, area, uuid.NewString(), peer, binding)
	if err != nil {
		return err
	}
	if !changed(result, nil) {
		return ErrFederation
	}
	return nil
}

func (f *Federation) ProfileMemoryReceiveScopes(ctx context.Context, peer string) (map[string]ProfileMemoryReceiveScope, error) {
	scopes := make(map[string]ProfileMemoryReceiveScope)
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return scopes, ErrFederation
	}
	rows, err := f.s.db.QueryContext(ctx, `
		SELECT g.area,g.revision,g.digest FROM federation_profile_memory_receive g
		WHERE g.peer=? AND g.binding=? AND
			(g.area LIKE 'folder:%' OR EXISTS(SELECT 1 FROM federation_profile_access p WHERE g.peer=p.peer AND g.binding=p.binding))
		ORDER BY g.area`, peer, binding)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var area string
		var scope ProfileMemoryReceiveScope
		if err = rows.Scan(&area, &scope.Revision, &scope.Digest); err != nil {
			return nil, err
		}
		scopes[area] = scope
	}
	return scopes, rows.Err()
}

func (f *Federation) SaveProfileMemoryCopy(ctx context.Context, peer, area, revision string, sequence int64, items []ProfileMemoryCopyItem) error {
	_, _, folder := ParseFolderMemoryCopyArea(area)
	if !folder && (f.s.IsSourceDesk() || !IsProfileCodeMemoryArea(area)) || sequence <= 0 || !validID(revision) ||
		len(items) > ProfileMemoryCopyItems || f.Safe == nil {
		return ErrFederation
	}
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return ErrFederation
	}
	for _, item := range items {
		if item.Text == "" || !f.Safe(item.Text) {
			return ErrFederation
		}
		if item.Expires != "" {
			if _, err := time.Parse(time.RFC3339, item.Expires); err != nil {
				return ErrFederation
			}
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	result, err := f.s.db.ExecContext(ctx, `
		UPDATE federation_profile_memory_receive SET sequence=?,items=?,digest=?
		WHERE peer=? AND area=? AND binding=? AND revision=? AND sequence<?
		AND (? OR EXISTS(SELECT 1 FROM federation_profile_access WHERE peer=? AND binding=?))`,
		sequence, string(raw), hash(raw), peer, area, binding, revision, sequence, folder, peer, binding)
	if err != nil {
		return err
	}
	if !changed(result, nil) {
		return ErrFederation
	}
	f.s.touch("memory")
	return nil
}

func (f *Federation) readProfileMemoryCopy(ctx context.Context, peer, binding, area, revision, query string) ([]string, error) {
	var raw string
	err := f.s.db.QueryRowContext(ctx, `
		SELECT g.items FROM federation_profile_memory_receive g
		JOIN federation_profile_access p ON g.peer=p.peer AND g.binding=p.binding
		WHERE g.peer=? AND g.binding=? AND g.area=? AND g.revision=?`, peer, binding, area, revision).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var records []ProfileMemoryCopyItem
	if err := json.Unmarshal([]byte(raw), &records); err != nil {
		return nil, err
	}
	var items []string
	query = strings.ToLower(query)
	now := time.Now().UTC()
	for _, item := range records {
		if item.Expires != "" {
			expires, err := time.Parse(time.RFC3339, item.Expires)
			if err != nil || !expires.After(now) {
				continue
			}
		}
		if strings.Contains(strings.ToLower(item.Text), query) && f.Safe(item.Text) {
			items = append(items, item.Text)
		}
	}
	return items, nil
}

func (f *Federation) SetProfileMemorySend(peer, area string, allow bool) error {
	_, baseArea, folder := ParseFolderMemoryCopyArea(area)
	if !validID(peer) || !folder && (!f.s.IsSourceDesk() || !IsProfileCodeMemoryArea(area)) {
		return ErrFederation
	}
	if !folder {
		baseArea = area
	}
	if !allow {
		_, err := f.s.db.Exec("UPDATE federation_profile_memory_send SET enabled=0,pending=1 WHERE peer=? AND area=? AND enabled=1", peer, area)
		return err
	}
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return ErrFederation
	}
	result, err := f.s.db.Exec(`
		INSERT INTO federation_profile_memory_send(peer,area,binding,enabled,pending)
		SELECT ?,?,?,1,1 FROM memory_areas WHERE name=? AND forget=0
		ON CONFLICT(peer,area) DO UPDATE SET binding=excluded.binding,enabled=1,pending=1`, peer, area, binding, baseArea)
	if err != nil {
		return err
	}
	if !changed(result, nil) {
		return ErrFederation
	}
	return nil
}

func (f *Federation) ProfileMemorySendAreas(ctx context.Context) ([]ProfileMemorySendArea, error) {
	rows, err := f.s.db.QueryContext(ctx, `
		SELECT peer,area,binding,sequence,enabled,pending FROM federation_profile_memory_send
		WHERE enabled>0 OR pending>0 ORDER BY enabled,peer,area`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProfileMemorySendArea
	for rows.Next() {
		var area ProfileMemorySendArea
		if err := rows.Scan(&area.Peer, &area.Area, &area.Binding, &area.Sequence, &area.Enabled, &area.Pending); err != nil {
			return nil, err
		}
		out = append(out, area)
	}
	return out, rows.Err()
}

func (f *Federation) NextProfileMemorySend(ctx context.Context, area ProfileMemorySendArea) (int64, error) {
	var next int64
	err := f.s.db.QueryRowContext(ctx, `
		UPDATE federation_profile_memory_send SET sequence=sequence+1
		WHERE peer=? AND area=? AND binding=? AND sequence=? AND enabled=? AND pending=?
		RETURNING sequence`, area.Peer, area.Area, area.Binding, area.Sequence, area.Enabled, area.Pending).Scan(&next)
	return next, err
}

func (f *Federation) AckProfileMemoryRevoke(ctx context.Context, area ProfileMemorySendArea) error {
	_, err := f.s.db.ExecContext(ctx, `
		UPDATE federation_profile_memory_send SET pending=0
		WHERE peer=? AND area=? AND binding=? AND sequence=? AND enabled=0`, area.Peer, area.Area, area.Binding, area.Sequence)
	return err
}

func (f *Federation) ProfileMemoryCopyItems(ctx context.Context, area string) ([]ProfileMemoryCopyItem, error) {
	if !f.s.IsSourceDesk() || !IsProfileCodeMemoryArea(area) || f.Safe == nil {
		return nil, ErrFederation
	}
	return f.profileMemoryCopyItems(ctx, area, nil)
}

// FolderMemoryConsumers finds currently authorized clients for this exact
// folder. A parent or a different folder sharing the same area is insufficient.
func (s *Store) FolderMemoryConsumers(digest, area string) ([]int64, error) {
	if FolderMemoryCopyArea(digest, area) == "" {
		return nil, ErrFederation
	}
	clients, err := s.MemoryConsumers()
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, c := range clients {
		if c.Kind == ConsumerMCP && (c.Name == "Codex" || c.Name == "pi") &&
			strings.HasPrefix(c.Path, "/") && hash([]byte(c.Path)) == digest && c.Has(area) {
			ids = append(ids, c.ID)
		}
	}
	return ids, nil
}

func (f *Federation) FolderMemoryCopyItems(ctx context.Context, scope string) ([]ProfileMemoryCopyItem, error) {
	digest, area, ok := ParseFolderMemoryCopyArea(scope)
	if !ok || f.Safe == nil {
		return nil, ErrFederation
	}
	clients, err := f.s.FolderMemoryConsumers(digest, area)
	if err != nil || len(clients) == 0 {
		return nil, err
	}
	return f.profileMemoryCopyItems(ctx, area, clients)
}

func (f *Federation) profileMemoryCopyItems(ctx context.Context, area string, clients []int64) ([]ProfileMemoryCopyItem, error) {
	ids, err := json.Marshal(clients)
	if err != nil {
		return nil, err
	}
	// Published history findings have no ordinary memory session. The approved
	// candidate is their provenance, and its original access must still hold.
	rows, err := f.s.db.QueryContext(ctx, `
		WITH allowed_clients AS (SELECT value AS id FROM json_each(?))
		SELECT m.text,m.expires FROM memories m JOIN memory_areas a ON a.name=m.area
		WHERE a.name=? AND a.forget=0 AND m.status='ok' AND m.replaced=0 AND m.confirmed=1
		  AND m.kind IN ('fact','lesson') AND (m.expires='' OR m.expires>?)
		  AND (?
		    OR EXISTS (SELECT 1 FROM memory_sessions s JOIN memory_consumers mc ON mc.id=s.consumer_id
		      WHERE s.id=m.session_id AND mc.kind='mcp' AND mc.name IN ('Codex','pi')
		        AND mc.id IN (SELECT id FROM allowed_clients)
		        AND EXISTS (SELECT 1 FROM json_each(mc.areas) WHERE value=a.name))
		    OR (m.session_id=0 AND EXISTS (
		      SELECT 1 FROM memory_history_candidates c
		      JOIN memory_history_sessions h ON h.id=c.session
		      JOIN memory_consumers mc ON mc.id=h.consumer AND mc.kind='mcp' AND mc.name=h.agent AND mc.path=h.path
		      JOIN agents d ON d.name=h.device AND d.fingerprint=h.fingerprint AND d.state='ok' AND d.role NOT IN ('шлюз','Шлюз')
		      WHERE c.memory_id=m.id AND c.approved=1 AND c.kind=m.kind AND c.body=m.text
		        AND h.area=a.name AND h.path NOT IN ('','/') AND h.agent IN ('Codex','pi')
		        AND mc.id IN (SELECT id FROM allowed_clients)
		        AND EXISTS (SELECT 1 FROM json_each(mc.areas) WHERE value=a.name)
		        AND EXISTS (SELECT 1 FROM json_each(d.allowed) WHERE value='память')
		        AND (a.confirm='auto' OR (a.confirm='ask' AND EXISTS (
		          SELECT 1 FROM memory_history_permissions p
		          WHERE p.device=h.device AND p.fingerprint=h.fingerprint AND p.consumer=h.consumer
		            AND p.agent=h.agent AND p.path=h.path AND p.area=h.area AND p.approved=1)))
		        AND json_array_length(c.sources)>0 AND `+candidateSourcesPresent+`
		    )))
		ORDER BY m.id DESC LIMIT ?`, string(ids), area, time.Now().UTC().Format(time.RFC3339), clients == nil, ProfileMemoryCopyItems)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProfileMemoryCopyItem, 0, ProfileMemoryCopyItems)
	for rows.Next() {
		var item ProfileMemoryCopyItem
		if err := rows.Scan(&item.Text, &item.Expires); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	safe := items[:0]
	for _, item := range items {
		if item.Text != "" && f.Safe(item.Text) {
			safe = append(safe, item)
		}
	}
	return safe, nil
}

func ProfileMemoryCopyDigest(items []ProfileMemoryCopyItem) string {
	raw, _ := json.Marshal(items)
	return hash(raw)
}
