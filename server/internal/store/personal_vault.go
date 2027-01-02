package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

const personalKind = "desk-private"

type PersonalItem struct {
	ID, Kind, Title, Folder string
	Fields                  map[string]string
	ReplaceBy               string `json:",omitempty"`
	Version                 int64  `json:",omitempty"`
}

var ErrPersonalItemReplaceBy = errors.New("укажите дату следующей замены в формате ГГГГ-ММ-ДД")

func validatePersonalItemReplaceBy(value string) error {
	if value == "" {
		return nil
	}
	date, err := time.Parse(time.DateOnly, value)
	if err != nil || date.Year() == 0 || date.Format(time.DateOnly) != value {
		return ErrPersonalItemReplaceBy
	}
	return nil
}

// В обычном каталоге секретов нет даже названий. Ротация ключа
// обрабатывает зашифрованные записи вместе с остальными строками.
func (s *Store) PersonalItems() ([]PersonalItem, error) {
	rows, err := s.db.Query("SELECT name,value FROM secrets WHERE kind=?", personalKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []PersonalItem
	for rows.Next() {
		var id, cipher string
		if err := rows.Scan(&id, &cipher); err != nil {
			return nil, err
		}
		var item PersonalItem
		if !secret.Encrypted(cipher) || json.Unmarshal([]byte(s.open(cipher)), &item) != nil || item.ID != id {
			return nil, fmt.Errorf("не удалось открыть хранилище")
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Title < items[j].Title })
	return items, rows.Err()
}

func (s *Store) AddPersonalItem(item PersonalItem) (string, error) {
	return s.addPersonalItem(s.db, item)
}

type personalVaultWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func (s *Store) addPersonalItem(writer personalVaultWriter, item PersonalItem) (string, error) {
	if err := validatePersonalItemReplaceBy(item.ReplaceBy); err != nil {
		return "", err
	}
	item.Version = 0
	if s.box == nil || s.SecretProblem() != "" {
		return "", fmt.Errorf("проверьте ключ шифрования пространства")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	item.ID = "_" + hex.EncodeToString(id[:])
	data, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	sealed, err := s.box.Seal(string(data))
	if err != nil {
		return "", err
	}
	_, err = writer.Exec("INSERT INTO secrets(name,kind,value,public,note,created,created_by) VALUES(?,?,?,'','',?,?)", item.ID, personalKind, sealed, time.Now().UTC().Format(time.RFC3339), SecretByCore)
	return item.ID, err
}

func (s *Store) DeletePersonalItem(id string) error {
	_, err := s.db.Exec("DELETE FROM secrets WHERE name=? AND kind=?", id, personalKind)
	return err
}
