package store

import (
	"crypto/rand"
	"errors"
	"fmt"
)

var ErrClosedProfile = errors.New("это закрытый исходный профиль. Запуск сервера для него запрещён")

// WorkspaceInventory не раскрывает имён и содержимого записей.
// Закрытый профиль может проверяться только без запуска обычной миграции.
func (s *Store) WorkspaceInventory() (map[string]int64, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	schema, err := s.Schema()
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	for _, name := range append(append([]string{}, countedTables...), "file_sources", "memory_places", "memory_vectors", "memory_nodes", "memory_edges") {
		if _, ok := schema[name]; !ok {
			continue
		}
		var n int64
		if err := s.db.QueryRow("SELECT count(*) FROM " + name).Scan(&n); err != nil {
			return nil, err
		}
		counts[name] = n
	}
	if _, ok := counts["attachments"]; !ok {
		return nil, errors.New("неизвестная схема исходной базы")
	}
	if _, ok := counts["file_sources"]; ok {
		var broken int
		if err := s.db.QueryRow("SELECT count(*) FROM file_sources f LEFT JOIN attachments a ON f.file_id=a.id WHERE a.id IS NULL").Scan(&broken); err != nil {
			return nil, err
		}
		if broken != 0 {
			return nil, fmt.Errorf("потеряны связи с вложениями (%d)", broken)
		}
	}
	return counts, nil
}

// Для сверки переноса требуется именно локальная копия каждого вложения.
func (s *Store) CheckWorkspaceFiles(check func(key, path, digest string) error) error {
	rows, err := s.db.Query("SELECT key,path,sha256 FROM attachments")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, path, digest string
		if err = rows.Scan(&key, &path, &digest); err != nil {
			return err
		}
		if err = check(key, path, digest); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) ClosedWorkspace() (bool, error) {
	var closed bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='workspace_source')").Scan(&closed)
	return closed, err
}

// SealWorkspace вызывается только для проверенной, ещё не опубликованной
// копии. Закрытая копия получает новый ID пространства, сохраняя исходное
// происхождение. В оригинале действующие ключи и права не меняются.
func (s *Store) SealWorkspace() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE workspace_source(singleton INTEGER PRIMARY KEY CHECK(singleton=1));
 INSERT INTO workspace_source VALUES(1);
 DELETE FROM workspace_rules;
 DELETE FROM workspace_facts;
 DELETE FROM workspace_members;
 UPDATE api_tokens SET revoked=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE revoked='';
 UPDATE workspace SET blocked='[]', id=? WHERE singleton=1`, "ws_"+rand.Text()); err != nil {
		return err
	}
	return tx.Commit()
}
