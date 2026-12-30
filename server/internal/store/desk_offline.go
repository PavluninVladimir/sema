package store

import (
	"encoding/json"
	"fmt"
	"time"
)

type deskObject struct {
	Account, Key string
	Loaded       time.Time
	Data         json.RawMessage
}

// Повторная синхронизация заменяет объект того же источника. Проверяем
// принадлежность и внутри зашифрованных данных, как у снимков встреч.
func (s *Store) SaveDeskObject(account, key string, ttl time.Duration, value any) error {
	if s.box == nil || ttl <= 0 {
		return fmt.Errorf("недоступно локальное хранение")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	now := time.Now()
	raw, err := json.Marshal(deskObject{account, key, now, data})
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal(string(raw))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO desk_offline(account,object,expires,payload) VALUES(?,?,?,?)
 ON CONFLICT(account,object) DO UPDATE SET expires=excluded.expires,payload=excluded.payload`, account, key, now.Add(ttl).Unix(), sealed)
	return err
}
func (s *Store) DeskObject(account, key string, value any) time.Time {
	if s.box == nil {
		return time.Time{}
	}
	var sealed string
	if s.db.QueryRow("SELECT payload FROM desk_offline WHERE account=? AND object=? AND expires>unixepoch()", account, key).Scan(&sealed) != nil {
		return time.Time{}
	}
	raw, err := s.box.Open(sealed)
	var m deskObject
	if err != nil || json.Unmarshal([]byte(raw), &m) != nil || m.Account != account || m.Key != key || m.Loaded.After(time.Now()) || json.Unmarshal(m.Data, value) != nil {
		return time.Time{}
	}
	return m.Loaded
}
func (s *Store) HasDeskObject(account, key string) bool {
	var n int
	return s.db.QueryRow("SELECT 1 FROM desk_offline WHERE account=? AND object=? AND expires>unixepoch()", account, key).Scan(&n) == nil
}
