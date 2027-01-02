package store

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

type ProfileCodeMemory struct {
	Area, Revision string
	Areas          []string
	Items          []string
	NoAreas        bool
	Replica        bool
}

func IsProfileCodeMemoryArea(area string) bool {
	project, ok := strings.CutPrefix(area, "код:")
	if len(area) > 180 || strings.TrimSpace(area) != area || strings.ContainsAny(area, "\n\r\t") {
		return false
	}
	projectArea, named := strings.CutPrefix(area, "project-")
	return area == "код" || ok && strings.TrimSpace(project) != "" || named && strings.TrimSpace(projectArea) != ""
}

func (f *Federation) SetProfileCodeMemory(peer, area string, allow bool) error {
	if !validID(peer) || !IsProfileCodeMemoryArea(area) {
		return ErrFederation
	}
	if !allow {
		_, err := f.s.db.Exec("DELETE FROM federation_profile_memory WHERE peer=? AND area=?", peer, area)
		return err
	}
	binding := f.ProfileBinding(peer)
	if binding == "" {
		return ErrFederation
	}
	result, err := f.s.db.Exec(`
		INSERT INTO federation_profile_memory(peer, area, binding, revision)
		SELECT p.peer, a.name, p.binding, ? FROM federation_profile_access p, memory_areas a
		WHERE p.peer=? AND p.binding=? AND a.name=?
		ON CONFLICT(peer,area) DO UPDATE SET binding=excluded.binding,
		  revision=CASE WHEN binding=excluded.binding THEN revision ELSE excluded.revision END`,
		uuid.NewString(), peer, binding, area)
	if err != nil {
		return err
	}
	if !changed(result, nil) {
		return ErrFederation
	}
	return nil
}

// GrantedProfileCodeMemory reports the scopes of the current pair only.
func (f *Federation) GrantedProfileCodeMemory(ctx context.Context, peer string) ([]string, error) {
	scopes, err := f.profileCodeMemoryScopes(ctx, peer, f.ProfileBinding(peer), false)
	areas := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		areas = append(areas, scope.area)
	}
	return areas, err
}

type profileCodeMemoryScope struct {
	area, revision string
	replica        bool
}

func (f *Federation) profileCodeMemoryScopes(ctx context.Context, peer, binding string, includeCopy bool) ([]profileCodeMemoryScope, error) {
	if binding == "" {
		return nil, ErrFederation
	}
	rows, err := f.s.db.QueryContext(ctx, `
		SELECT g.area, g.revision, 1 FROM federation_profile_memory_receive g
		  JOIN federation_profile_access p ON g.peer=p.peer AND g.binding=p.binding
		WHERE g.peer=? AND g.binding=? AND ?
		UNION ALL
		SELECT g.area, g.revision, 0 FROM federation_profile_memory g
		  JOIN federation_profile_access p ON g.peer=p.peer AND g.binding=p.binding
		  JOIN memory_areas a ON g.area=a.name
		WHERE g.peer=? AND g.binding=? AND NOT EXISTS (
			SELECT 1 FROM federation_profile_memory_receive r
			WHERE r.peer=g.peer AND r.binding=g.binding AND r.area=g.area AND ?)
		ORDER BY 1`, peer, binding, includeCopy, peer, binding, includeCopy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var scopes []profileCodeMemoryScope
	for rows.Next() {
		var scope profileCodeMemoryScope
		if err = rows.Scan(&scope.area, &scope.revision, &scope.replica); err != nil {
			return nil, err
		}
		if IsProfileCodeMemoryArea(scope.area) {
			scopes = append(scopes, scope)
		}
	}
	return scopes, rows.Err()
}

// ReadProfileCodeMemory exposes a text projection for one device and one
// explicit scope. The grant is independent of permission to send memory to models.
func (f *Federation) ReadProfileCodeMemory(ctx context.Context, peer, area, query string) (ProfileCodeMemory, error) {
	var view ProfileCodeMemory
	if !f.ProfileAllowed(peer) || f.Safe == nil || len(query) > 1024 {
		return view, ErrFederation
	}
	binding := f.ProfileBinding(peer)
	scopes, err := f.profileCodeMemoryScopes(ctx, peer, binding, true)
	if err != nil {
		return view, err
	}
	if !f.ProfileAllowed(peer) || f.ProfileBinding(peer) != binding {
		return ProfileCodeMemory{}, ErrFederation
	}
	var selected profileCodeMemoryScope
	for _, scope := range scopes {
		view.Areas = append(view.Areas, scope.area)
		if selected.area == "" && (area == "" || area == scope.area) {
			selected = scope
		}
	}
	if selected.area == "" {
		if len(scopes) == 0 {
			areas, err := f.s.MemoryAreas()
			if err != nil {
				return view, err
			}
			if !f.ProfileAllowed(peer) || f.ProfileBinding(peer) != binding {
				return ProfileCodeMemory{}, ErrFederation
			}
			view.NoAreas = true
			for _, candidate := range areas {
				if IsProfileCodeMemoryArea(candidate.Name) {
					view.NoAreas = false
					break
				}
			}
			if view.NoAreas {
				return view, nil
			}
		}
		return view, ErrFederation
	}
	if selected.replica {
		items, err := f.readProfileMemoryCopy(ctx, peer, binding, selected.area, selected.revision, query)
		if err != nil || !f.ProfileAllowed(peer) || f.ProfileBinding(peer) != binding {
			return ProfileCodeMemory{}, ErrFederation
		}
		view.Area, view.Items, view.Replica = selected.area, items, true
		var current string
		err = f.s.db.QueryRowContext(ctx, `SELECT revision FROM federation_profile_memory_receive
			WHERE peer=? AND area=? AND binding=?`, peer, selected.area, binding).Scan(&current)
		if err != nil || current != selected.revision {
			return ProfileCodeMemory{}, ErrFederation
		}
		view.Revision = hash([]byte(encode([]string{peer, binding, selected.revision})))
		return view, nil
	}
	rows, err := f.s.db.QueryContext(ctx, `
		SELECT m.text FROM memories m
		  JOIN federation_profile_memory g ON m.area=g.area
		  JOIN federation_profile_access p ON g.peer=p.peer AND g.binding=p.binding
		  JOIN memory_areas a ON g.area=a.name
		WHERE g.peer=? AND g.binding=? AND g.area=? AND g.revision=?
		  AND m.status='ok' AND m.replaced=0 AND m.confirmed=1 AND m.kind IN ('fact','lesson')
		  AND (m.expires='' OR m.expires>?) AND instr(lower(m.text),lower(?))>0
		ORDER BY m.id DESC LIMIT 50`, peer, binding, selected.area, selected.revision, time.Now().UTC().Format(time.RFC3339), query)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	view.Area = selected.area
	var texts []string
	for rows.Next() {
		var item string
		if err = rows.Scan(&item); err != nil {
			return ProfileCodeMemory{}, err
		}
		texts = append(texts, item)
	}
	if err = rows.Err(); err != nil {
		return ProfileCodeMemory{}, err
	}
	if err = rows.Close(); err != nil {
		return ProfileCodeMemory{}, err
	}
	bytes := 0
	for _, item := range texts {
		if bytes+len(item) <= 64<<10 && f.Safe(item) {
			view.Items = append(view.Items, item)
			bytes += len(item)
		}
	}
	var revision string
	err = f.s.db.QueryRowContext(ctx, "SELECT revision FROM federation_profile_memory WHERE peer=? AND area=? AND binding=?", peer, selected.area, binding).Scan(&revision)
	if err != nil || revision != selected.revision || !f.ProfileAllowed(peer) || f.ProfileBinding(peer) != binding {
		return ProfileCodeMemory{}, ErrFederation
	}
	view.Revision = hash([]byte(encode([]string{peer, binding, revision})))
	return view, nil
}

// LocalCodeMemory reads the Desk's own areas of code memory.
func (s *Store) LocalCodeMemory(ctx context.Context, area, query string) (ProfileCodeMemory, error) {
	var view ProfileCodeMemory
	areas, err := s.MemoryAreas()
	if err != nil {
		return view, err
	}
	for _, candidate := range areas {
		if IsProfileCodeMemoryArea(candidate.Name) {
			view.Areas = append(view.Areas, candidate.Name)
			if view.Area == "" && (area == "" || area == candidate.Name) {
				view.Area = candidate.Name
			}
		}
	}
	view.NoAreas = len(view.Areas) == 0
	if view.Area == "" {
		return view, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT text FROM memories WHERE area=?
		  AND status='ok' AND replaced=0 AND confirmed=1 AND kind IN ('fact','lesson')
		  AND (expires='' OR expires>?)
		ORDER BY id DESC LIMIT 50`, view.Area, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return view, err
	}
	defer rows.Close()
	bytes := 0
	for rows.Next() {
		var item string
		if err = rows.Scan(&item); err != nil {
			return view, err
		}
		if bytes+len(item) <= 64<<10 && strings.Contains(strings.ToLower(item), query) {
			view.Items = append(view.Items, item)
			bytes += len(item)
		}
	}
	return view, rows.Err()
}
