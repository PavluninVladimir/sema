package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func (s *Store) migrateProjectSecrets() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS project_secrets (
 project TEXT NOT NULL, secret_id TEXT NOT NULL, PRIMARY KEY(project,secret_id)
);
CREATE INDEX IF NOT EXISTS project_secrets_secret ON project_secrets(secret_id);
CREATE TRIGGER IF NOT EXISTS project_secrets_project_removed AFTER DELETE ON personal_projects BEGIN
 DELETE FROM project_secrets WHERE project=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS project_secrets_record_removed AFTER DELETE ON secrets BEGIN
 DELETE FROM project_secrets WHERE secret_id=OLD.name;
END;`)
	return err
}

type ProjectSecret struct {
	ID, Title, Kind string
	ReplaceBy       string
	Personal        bool
}

// ProjectSecrets returns display data for one project in the open profile.
// Personal items store their title and type inside the encrypted record.
func (s *Store) ProjectSecrets(project string, linked bool) ([]ProjectSecret, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?)", project).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrWorkAccess
	}
	rows, err := tx.Query(`SELECT name,kind,CASE WHEN kind=? THEN value ELSE '' END FROM secrets AS v
 WHERE EXISTS(SELECT 1 FROM project_secrets WHERE project=? AND secret_id=v.name)=?`, personalKind, project, linked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ProjectSecret
	for rows.Next() {
		var item ProjectSecret
		var ciphertext string
		if err := rows.Scan(&item.ID, &item.Kind, &ciphertext); err != nil {
			return nil, err
		}
		item.Title = item.ID
		if item.Kind == personalKind {
			var meta struct{ ID, Title, Kind, ReplaceBy string }
			if !secret.Encrypted(ciphertext) || json.Unmarshal([]byte(s.open(ciphertext)), &meta) != nil || meta.ID != item.ID {
				return nil, fmt.Errorf("не удалось открыть хранилище")
			}
			item.Title, item.Kind, item.ReplaceBy, item.Personal = meta.Title, meta.Kind, meta.ReplaceBy, true
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Title == list[j].Title {
			return list[i].ID < list[j].ID
		}
		return list[i].Title < list[j].Title
	})
	return list, nil
}

func (s *Store) SetProjectSecret(project, id string, link bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := "DELETE FROM project_secrets WHERE project=? AND secret_id=?"
	if link {
		query = "INSERT INTO project_secrets(project,secret_id) VALUES(?,?) ON CONFLICT DO NOTHING"
	}
	// Take the SQLite write lock before reading so concurrent changes cannot
	// invalidate the existence check or prevent upgrading a read transaction.
	if _, err := tx.Exec(query, project, id); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?)
 AND EXISTS(SELECT 1 FROM secrets WHERE name=?)`, project, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrWorkAccess
	}
	return tx.Commit()
}

func (s *Store) ProjectSecretTitle(project string) (string, error) {
	var title string
	if err := s.db.QueryRow("SELECT name FROM personal_projects WHERE id=?", project).Scan(&title); err != nil {
		return "", ErrWorkAccess
	}
	return title, nil
}

func (s *Store) AddProjectPersonalItem(project string, item PersonalItem) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := s.addPersonalItem(tx, item)
	if err != nil {
		return err
	}
	result, err := tx.Exec("INSERT INTO project_secrets(project,secret_id) SELECT id,? FROM personal_projects WHERE id=?", id, project)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return ErrWorkAccess
	}
	return tx.Commit()
}

var ErrPersonalItemConflict = errors.New("запись хранилища изменилась")

const personalProjectItemScope = `name=? AND kind=? AND EXISTS(
 SELECT 1 FROM project_secrets l JOIN personal_projects p ON p.id=l.project WHERE l.project=? AND l.secret_id=secrets.name
)`

// PersonalProjectItem opens only an encrypted personal entry linked to the requested project.
func (s *Store) PersonalProjectItem(project, id string) (PersonalItem, error) {
	item, _, err := s.personalProjectItem(project, id)
	return item, err
}

func (s *Store) personalProjectItem(project, id string) (PersonalItem, string, error) {
	var ciphertext string
	err := s.db.QueryRow("SELECT value FROM secrets WHERE "+personalProjectItemScope, id, personalKind, project).Scan(&ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalItem{}, "", ErrWorkAccess
	}
	if err != nil {
		return PersonalItem{}, "", err
	}
	var item PersonalItem
	if !secret.Encrypted(ciphertext) || json.Unmarshal([]byte(s.open(ciphertext)), &item) != nil || item.ID != id {
		return PersonalItem{}, "", fmt.Errorf("не удалось открыть хранилище")
	}
	return item, ciphertext, nil
}

// UpdateProjectPersonalItem changes the shared vault entry in place, preserving
// every project link and rejecting stale versions and links removed during the edit.
func (s *Store) UpdateProjectPersonalItem(project, id string, expected int64, updated PersonalItem) error {
	if err := validatePersonalItemReplaceBy(updated.ReplaceBy); err != nil {
		return err
	}
	item, ciphertext, err := s.personalProjectItem(project, id)
	if err != nil {
		return err
	}
	if item.Version != expected {
		return ErrPersonalItemConflict
	}
	if s.box == nil || s.SecretProblem() != "" {
		return fmt.Errorf("проверьте ключ шифрования пространства")
	}
	updated.ID, updated.Kind, updated.Version = item.ID, item.Kind, item.Version+1
	data, err := json.Marshal(updated)
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal(string(data))
	if err != nil {
		return err
	}
	changedSchedule := item.ReplaceBy != updated.ReplaceBy
	err = s.workTx(func(tx *sql.Tx) error {
		result, err := tx.Exec("UPDATE secrets SET value=? WHERE "+personalProjectItemScope+" AND value=?", sealed, id, personalKind, project, ciphertext)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrPersonalItemConflict
		}
		if !changedSchedule {
			return nil
		}
		if err := closePersonalVaultReminder(tx, id, time.Now().Format(time.RFC3339)); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM personal_vault_reminders WHERE item=?", id)
		return err
	})
	if err == nil && changedSchedule {
		s.touch(ScreenNotifications)
	}
	return err
}
