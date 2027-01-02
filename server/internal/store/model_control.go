package store

import "database/sql"

// Device-local ownership journal, excluded from settings replication.
func (s *Store) LoadModelControl() ([]byte, error) {
	var raw []byte
	err := s.db.QueryRow("SELECT state FROM model_control WHERE id=1").Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return raw, err
}

func (s *Store) SaveModelControl(raw []byte) error {
	_, err := s.db.Exec("INSERT OR REPLACE INTO model_control(id,state) VALUES(1,?)", raw)
	return err
}
