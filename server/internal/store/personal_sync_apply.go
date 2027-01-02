package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
)

func (s *Store) ApplyPersonalSync(ctx context.Context, peer string, batch PersonalSyncBatch) (PersonalSyncResult, error) {
	changes, err := validatePersonalSync(batch)
	if err != nil {
		return PersonalSyncResult{}, err
	}
	tx, replica, err := s.beginPersonalSync(ctx, peer)
	if err != nil {
		return PersonalSyncResult{}, err
	}
	defer tx.Rollback()
	if batch.Replica == replica {
		return PersonalSyncResult{}, fmt.Errorf("%w: узел указал локальную базу", ErrPersonalSync)
	}
	if err := bindPersonalSyncPeer(ctx, tx, peer, batch.Replica); err != nil {
		return PersonalSyncResult{}, err
	}
	current, err := capturePersonalSync(ctx, tx, replica)
	if err != nil {
		return PersonalSyncResult{}, err
	}
	result, err := mergePersonalSync(ctx, tx, peer, replica, current, changes)
	if err != nil {
		return PersonalSyncResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PersonalSyncResult{}, err
	}
	if result.Applied > 0 {
		s.touch(ScreenTasks, "tasks:personal", "tasks:personal~wiki", ScreenNotifications)
	}
	return result, nil
}

func mergePersonalSync(ctx context.Context, tx *sql.Tx, peer, replica string, current []PersonalSyncRecord, changes []personalSyncChange) (PersonalSyncResult, error) {
	result := PersonalSyncResult{}
	local := make(map[personalSyncKey]PersonalSyncRecord, len(current))
	for _, record := range current {
		local[record.key()] = record
	}
	pending := make([]personalSyncChange, 0, len(changes))
	for _, change := range changes {
		old := local[change.key()]
		// A peer may echo a local edit but cannot create a newer local clock.
		if change.Clock[replica] > old.Clock[replica] {
			return result, ErrPersonalSync
		}
		if personalSyncDominates(old.Clock, change.Clock) {
			if personalSyncDominates(change.Clock, old.Clock) && !samePersonalSyncValue(old, change.PersonalSyncRecord) {
				return result, ErrPersonalSync
			}
			continue
		}
		if samePersonalSyncValue(old, change.PersonalSyncRecord) {
			for node, version := range old.Clock {
				change.Clock[node] = max(version, change.Clock[node])
			}
			if err := savePersonalSyncHead(ctx, tx, change.PersonalSyncRecord); err != nil {
				return result, err
			}
			continue
		}
		if !personalSyncDominates(change.Clock, old.Clock) || !canExportPersonalSync(old) && old.Clock != nil {
			if err := addPersonalSyncConflict(ctx, tx, peer, change.PersonalSyncRecord); err != nil {
				return result, err
			}
			result.Conflicts++
			continue
		}
		pending = append(pending, change)
	}
	// Remove links before their endpoints and insert endpoints before their
	// links. Hierarchy and completion constraints can require a second pass.
	slices.SortStableFunc(pending, func(a, b personalSyncChange) int {
		return personalSyncOrder(a) - personalSyncOrder(b)
	})
	for len(pending) > 0 {
		unready := pending[:0]
		for _, change := range pending {
			if _, err := tx.ExecContext(ctx, "SAVEPOINT personal_sync_row"); err != nil {
				return result, err
			}
			err := change.write(ctx, tx)
			if err != nil && !personalSyncConstraint(err) {
				return result, err
			}
			if err != nil {
				if _, err := tx.ExecContext(ctx, "ROLLBACK TO personal_sync_row"); err != nil {
					return result, err
				}
				unready = append(unready, change)
			} else {
				if err := savePersonalSyncHead(ctx, tx, change.PersonalSyncRecord); err != nil {
					return result, err
				}
				result.Applied++
			}
			if _, err := tx.ExecContext(ctx, "RELEASE personal_sync_row"); err != nil {
				return result, err
			}
		}
		if len(unready) == len(pending) {
			for _, change := range unready {
				if err := addPersonalSyncConflict(ctx, tx, peer, change.PersonalSyncRecord); err != nil {
					return result, err
				}
				result.Conflicts++
			}
			break
		}
		pending = unready
	}
	return result, nil
}

func personalSyncOrder(c personalSyncChange) int {
	switch {
	case c.fields == nil && c.kind.link():
		return 0
	case c.fields == nil && c.Kind != "projects":
		return 1
	case c.fields != nil && c.Kind == "projects":
		return 2
	case c.fields != nil && !c.kind.link():
		return 3
	case c.fields == nil:
		return 4
	default:
		return 5
	}
}

func addPersonalSyncConflict(ctx context.Context, tx *sql.Tx, peer string, r PersonalSyncRecord) error {
	clock, err := json.Marshal(r.Clock)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO personal_sync_conflicts(peer,kind,id,ref,clock,payload) VALUES(?,?,?,?,?,?)
	ON CONFLICT(peer,kind,id,ref,clock) DO NOTHING`, peer, r.Kind, r.ID, r.Ref, string(clock), string(r.Values))
	return err
}

func canExportPersonalSync(r PersonalSyncRecord) bool {
	k := personalSyncKindFor(r.Kind)
	if k == nil || !validPersonalSyncID(r.ID) || !personalSyncPlain(r.ID) || !personalSyncPlain(r.Ref) ||
		k.link() && !validPersonalSyncID(r.Ref) {
		return false
	}
	_, err := k.decode(r.Values)
	return err == nil
}

// PersonalSyncConflicts returns durable copies for owner-side conflict review.
func (s *Store) PersonalSyncConflicts(ctx context.Context, peer string) ([]PersonalSyncRecord, error) {
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='personal_sync_conflicts')").Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT kind,id,ref,clock,payload FROM personal_sync_conflicts WHERE peer=? ORDER BY created,kind,id,ref,clock", peer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []PersonalSyncRecord
	for rows.Next() {
		var record PersonalSyncRecord
		var clockJSON, values string
		if err := rows.Scan(&record.Kind, &record.ID, &record.Ref, &clockJSON, &values); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(clockJSON), &record.Clock); err != nil {
			return nil, err
		}
		if values != "" {
			record.Values = json.RawMessage(values)
		}
		records = append(records, record)
	}
	return records, rows.Err()
}
