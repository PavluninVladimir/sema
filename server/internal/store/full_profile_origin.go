package store

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

func (s *Store) FullProfileWorkspace() (string, error) {
	var workspace string
	err := s.db.QueryRow("SELECT id FROM workspace WHERE singleton=1").Scan(&workspace)
	return workspace, err
}

func (s *Store) FullProfileOrigin() (workspace, node string, err error) {
	err = s.db.QueryRow("SELECT workspace_id,node_id FROM profile_origin WHERE singleton=1").Scan(&workspace, &node)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// EnsureFullProfileOrigin is called during creation, or after the owner
// explicitly confirms the origin of a pre-existing workspace.
func (s *Store) EnsureFullProfileOrigin() (workspace, node string, err error) {
	_, err = s.db.Exec(`INSERT INTO profile_origin(singleton,workspace_id,node_id)
 SELECT 1,id,? FROM workspace WHERE singleton=1 ON CONFLICT(singleton) DO NOTHING`, uuid.NewString())
	if err != nil {
		return "", "", err
	}
	return s.FullProfileOrigin()
}

// SaveReturnedFullProfile commits the local executor switch and read-only
// return metadata together, keeping the receipt retryable on failure.
func (s *Store) SaveReturnedFullProfile(value string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockSettingVersions(tx); err != nil {
		return err
	}
	changes := []SettingChange{{Key: "profile.backend_peer", Removed: true}, {Key: "profile.full_state", After: value}}
	for i, entry := range changes {
		if err := tx.QueryRow("SELECT COALESCE((SELECT value FROM settings WHERE key=?),'')", entry.Key).Scan(&changes[i].Before); err != nil {
			return err
		}
	}
	return s.commitSettingChanges(tx, changes, nil)
}
