package store

import (
	"database/sql"
	"strings"
)

// Backup artifacts may be uploaded by the regular backup worker. Only
// confirmed records in the normal memory tables belong in those artifacts.
func RemoveMemoryHistoryFromSnapshot(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'
		AND name IN ('memory_history_messages','memory_history_candidates','memory_history_sessions',
		            'memory_history_permissions','memory_history_removed')`)
	if err != nil {
		return err
	}
	var deletes []string
	for rows.Next() {
		var table string
		if err = rows.Scan(&table); err != nil {
			rows.Close()
			return err
		}
		deletes = append(deletes, "DELETE FROM "+table)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if len(deletes) == 0 {
		return nil
	}
	if _, err = db.Exec(`PRAGMA secure_delete=ON`); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(strings.Join(deletes, ";")); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = db.Exec(`VACUUM`)
	return err
}
