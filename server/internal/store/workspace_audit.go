package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

// Подробности лежат в штатном журнале с его же сроком хранения.
// В журнал не входят запрос, адрес файла, имя вложения, текст или вектор.
type WorkspaceEvent struct {
	At        string           `json:"at"`
	Account   string           `json:"account"`
	Operation string           `json:"operation"`
	Effect    workspace.Effect `json:"effect"`
	File      int64            `json:"file,omitempty"`
	Version   string           `json:"version,omitempty"`
	Member    string           `json:"member,omitempty"`
}

func workspaceActor(t *APIToken) string { return fmt.Sprintf("workspace:%d", t.ID) }

func logWorkspace(tx *sql.Tx, t *APIToken, m workspace.Membership, event WorkspaceEvent) error {
	now := time.Now()
	if !m.Active(now) {
		return ErrWorkspaceAccess
	}
	event.At = now.UTC().Format(time.RFC3339)
	event.Account = m.Account
	note, err := json.Marshal(event)
	if err != nil {
		return err
	}
	status := 403
	if event.Effect == workspace.Allow {
		status = 200
	}
	_, err = tx.Exec("INSERT INTO access_log(at,who,method,path,status,note) VALUES(?,?,'WORKSPACE',?,?,?)", event.At, workspaceActor(t), m.Workspace, status, string(note))
	return err
}

// Смена удостоверения разделяет личные истории даже при совпадении псевдонима.
// Идентификаторы версий и назначений доступны только владельцу.
func (s *Store) WorkspaceHistory(t *APIToken, space string, before int64) ([]WorkspaceRecord, error) {
	if before < 0 || space == "" {
		return nil, ErrWorkspaceAccess
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	m, _, err := membership(tx, t, space)
	if err != nil {
		return nil, err
	}
	query := "SELECT id,note FROM access_log WHERE method='WORKSPACE' AND path=? AND (?=0 OR id<?)"
	args := []any{space, before, before}
	if m.Role != workspace.Owner {
		query += " AND who=?"
		args = append(args, workspaceActor(t))
	}
	rows, err := tx.Query(query+" ORDER BY id DESC LIMIT 50", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []WorkspaceRecord{}
	for rows.Next() {
		var ev WorkspaceRecord
		var raw string
		if err := rows.Scan(&ev.ID, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &ev.WorkspaceEvent); err != nil {
			return nil, err
		}
		if m.Role != workspace.Owner {
			ev.Version = ""
			ev.Member = ""
			ev.File = 0
		}
		records = append(records, ev)
	}
	return records, rows.Err()
}

type WorkspaceRecord struct {
	ID int64 `json:"id"`
	WorkspaceEvent
}
