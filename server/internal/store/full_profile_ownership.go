package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/storage"
)

var ErrFullProfileOwnership = errors.New("Не удалось доказать происхождение части серверных записей. Данные сохранены")

type profileCopyOwner struct{ peer, binding string }

const profileOwnershipSchema = `
CREATE TABLE IF NOT EXISTS full_profile_ownership (
 group_key TEXT PRIMARY KEY NOT NULL, peer TEXT NOT NULL, binding TEXT NOT NULL,
 mixed INTEGER NOT NULL, own_blob INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0
);`

func prepareProfileOwnership(tx *sql.Tx) error {
	// Перед проверкой состава получаем блокировку записи SQLite.
	_, err := tx.Exec(profileOwnershipSchema + "UPDATE full_profile_ownership SET removed=removed WHERE 0")
	return err
}

func (s *Store) ApplyOwnedFullProfileGroup(peer, binding, name, base string, raw json.RawMessage, fileRoot string) error {
	if s.IsSourceDesk() || peer == "" || binding == "" || name == "" {
		return ErrFederation
	}
	return s.applyFullProfileSnapshot(map[string]string{name: base}, FullProfileSnapshot{
		Groups: map[string]json.RawMessage{name: raw},
	}, fileRoot, &profileCopyOwner{peer, binding})
}

func markProfileOwnership(tx *sql.Tx, owner profileCopyOwner, name string, existing bool, directory string) error {
	ownBlob := false
	if sha, file := strings.CutPrefix(name, "file/"); file && !existing && fullProfileFileKey(sha) && directory != "" {
		path := filepath.Join(directory, filepath.FromSlash(storage.Key(sha)))
		_, err := os.Lstat(path)
		ownBlob = errors.Is(err, os.ErrNotExist)
	}
	if !changed(tx.Exec(`INSERT INTO full_profile_ownership(group_key,peer,binding,mixed,own_blob)
 VALUES(?,?,?,?,?)
 ON CONFLICT(group_key) DO UPDATE SET group_key=excluded.group_key
 WHERE full_profile_ownership.peer=excluded.peer AND full_profile_ownership.binding=excluded.binding
 AND full_profile_ownership.removed=0`, name, owner.peer, owner.binding, existing, ownBlob)) {
		return ErrFullProfileOwnership
	}
	return nil
}

type profileOwnedGroup struct {
	name    string
	ownBlob bool
}

func profileOwnedGroups(tx *sql.Tx, owner profileCopyOwner) ([]profileOwnedGroup, error) {
	rows, err := tx.Query(`SELECT group_key,mixed,own_blob FROM full_profile_ownership
 WHERE peer=? AND binding=? AND removed=0 ORDER BY group_key`, owner.peer, owner.binding)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []profileOwnedGroup
	for rows.Next() {
		var group profileOwnedGroup
		var mixed bool
		if err := rows.Scan(&group.name, &mixed, &group.ownBlob); err != nil {
			return nil, err
		}
		if mixed {
			return nil, ErrFullProfileOwnership
		}
		out = append(out, group)
	}
	return out, rows.Err()
}

func (s *Store) VerifyOwnedFullProfileCleanup(peer, binding string, expected map[string]string, fileRoot string) error {
	return s.cleanOwnedFullProfile(peer, binding, expected, fileRoot, false)
}

func (s *Store) CleanupOwnedFullProfile(peer, binding string, expected map[string]string, fileRoot string) error {
	return s.cleanOwnedFullProfile(peer, binding, expected, fileRoot, true)
}

func (s *Store) cleanOwnedFullProfile(peer, binding string, expected map[string]string, directory string, remove bool) error {
	if s.IsSourceDesk() || peer == "" || binding == "" {
		return ErrFederation
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := prepareProfileOwnership(tx); err != nil {
		return err
	}
	owner := profileCopyOwner{peer, binding}
	groups, err := profileOwnedGroups(tx, owner)
	if err != nil {
		return err
	}
	current, err := s.profileGroupsTx(tx, "", directory)
	if err != nil {
		return err
	}
	revisions := current.Revisions()
	for _, group := range groups {
		if revisions[group.name] != expected[group.name] {
			return ErrFullProfileOwnership
		}
		if err := verifyProfileGroupRemoval(tx, group.name); err != nil {
			return err
		}
	}
	personal, err := profilePersonalCleanupPlan(tx, owner, expected)
	if err != nil {
		return err
	}
	gmail, err := profileGmailCleanupPlan(tx, owner, expected)
	if err != nil {
		return err
	}
	if err := s.applyProfileGmailCleanup(tx, owner, gmail, directory); err != nil {
		return err
	}
	var names []string
	for _, group := range groups {
		var gmailRemoved int
		if err := tx.QueryRow("SELECT removed FROM full_profile_ownership WHERE group_key=?", group.name).Scan(&gmailRemoved); err != nil {
			return err
		}
		if gmailRemoved != 0 {
			continue
		}
		if err := s.applyProfileGroupTx(tx, group.name, fullProfileDeleted, directory); err != nil {
			return err
		}
		removed := 1
		if group.ownBlob {
			removed = 2 // Сначала зафиксируем SQL, затем удалим байты, выдерживая повтор.
		}
		if _, err := tx.Exec("UPDATE full_profile_ownership SET removed=? WHERE group_key=?", removed, group.name); err != nil {
			return err
		}
		names = append(names, group.name)
	}
	if err := applyProfilePersonalCleanup(tx, personal); err != nil {
		return err
	}
	// Сверка проходит все ограничения удаления в той же последовательности,
	// но откатывает SQL и не удаляет байты из хранилища.
	if !remove {
		return tx.Rollback()
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.notifyProfileGroups(names)
	return s.removeOwnedProfileFiles(owner, directory)
}

func verifyProfileGroupRemoval(tx *sql.Tx, group string) error {
	sha, file := strings.CutPrefix(group, "file/")
	if !file {
		return nil
	}
	// Ссылка, созданная независимо в серверном проекте или шаре, защищает файл.
	var used bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attachments a WHERE a.sha256=? AND (
 EXISTS(SELECT 1 FROM project_files p WHERE p.file_id=a.id) OR EXISTS(SELECT 1 FROM file_shares f WHERE f.file=a.id)
 OR EXISTS(SELECT 1 FROM file_sources f WHERE f.file_id=a.id AND f.kind<>'mail' AND
  (f.kind<>'upload' OR f.ref<>'' OR f.account<>''))
 ))`, sha).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return ErrFullProfileOwnership
	}
	return nil
}

func (s *Store) removeOwnedProfileFiles(owner profileCopyOwner, directory string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := prepareProfileOwnership(tx); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT group_key FROM full_profile_ownership WHERE peer=? AND binding=? AND removed=2", owner.peer, owner.binding)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		names = append(names, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(names) == 0 {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return ErrFullProfileOwnership
	}
	defer root.Close()
	sort.Strings(names)
	for _, name := range names {
		sha, ok := strings.CutPrefix(name, "file/")
		if !ok || !fullProfileFileKey(sha) {
			return ErrFullProfileOwnership
		}
		key := filepath.FromSlash(storage.Key(sha))
		path := filepath.Join(directory, key)
		var used bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM attachments WHERE sha256=? OR key=? OR path=?)", sha, storage.Key(sha), path).Scan(&used); err != nil {
			return err
		}
		if !used {
			info, err := root.Lstat(key)
			if err == nil && (!info.Mode().IsRegular() || root.Remove(key) != nil) || err != nil && !errors.Is(err, os.ErrNotExist) {
				return ErrFullProfileOwnership
			}
		}
		if _, err := tx.Exec("UPDATE full_profile_ownership SET removed=1 WHERE group_key=?", name); err != nil {
			return err
		}
	}
	return tx.Commit()
}
