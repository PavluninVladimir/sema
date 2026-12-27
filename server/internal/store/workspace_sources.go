package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strconv"
)

// WorkspaceRef описывает версию на текущем сервере. Ссылка сама по себе
// никогда не предоставляет просмотр и не передаётся другому владельцу.
type WorkspaceRef struct {
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Version string `json:"version,omitempty"`
}
type WorkspaceLineage struct {
	Resource   WorkspaceRef   `json:"resource"`
	Sources    []WorkspaceRef `json:"sources"`
	Dependents []WorkspaceRef `json:"dependents"`
}

// В запросе разрешены только известные виды. SQL и версия исходят от сервера.
func resourceVersion(tx *sql.Tx, r WorkspaceRef) (WorkspaceRef, error) {
	var q string
	if r.Kind != "skill" {
		n, err := strconv.ParseInt(r.Key, 10, 64)
		if err != nil || n < 1 || strconv.FormatInt(n, 10) != r.Key {
			return r, ErrWorkspaceAccess
		}
	}
	switch r.Kind {
	case "file":
		q = "SELECT sha256 FROM attachments WHERE id=? AND sha256<>''"
	case "summary":
		q = "SELECT json_array(summary,sha256) FROM attachments WHERE id=? AND summary<>'' AND sha256<>''"
	case "fact":
		q = "SELECT json_array(kind,area,text,created,sources,expires) FROM memories WHERE id=? AND replaced=0 AND status='ok'"
	case "answer":
		q = "SELECT json_array(chat_id,content,created_at) FROM chat_msgs WHERE id=? AND role='assistant'"
	case "skill":
		q = "SELECT json_array(title,grp,keywords,when_,text,source,edited_at,enabled) FROM skills WHERE name=?"
	case "result":
		q = "SELECT json_array(last_run,last_result) FROM tasks WHERE id=? AND last_result<>''"
	default:
		return r, ErrWorkspaceAccess
	}
	var raw string
	if err := tx.QueryRow(q, r.Key).Scan(&raw); err != nil {
		return r, ErrWorkspaceAccess
	}
	if r.Kind != "file" {
		sum := sha256.Sum256([]byte(raw))
		raw = hex.EncodeToString(sum[:])
	}
	if r.Version != "" && r.Version != raw {
		return r, ErrWorkspaceAccess
	}
	r.Version = raw
	return r, nil
}

func linkVersions(tx *sql.Tx, result, source WorkspaceRef) error {
	// Каноническая структура, без склейки ключей и разбора пользовательского текста.
	out, err := json.Marshal(result)
	if err != nil {
		return err
	}
	in, err := json.Marshal(source)
	if err != nil {
		return err
	}
	if result == source {
		return ErrWorkspaceAccess
	}
	var cycle bool
	err = tx.QueryRow(`WITH RECURSIVE inputs(item) AS (
 SELECT source FROM workspace_sources WHERE result=?
 UNION SELECT e.source FROM workspace_sources e JOIN inputs p ON e.result=p.item)
 SELECT EXISTS(SELECT 1 FROM inputs WHERE item=?)`, string(in), string(out)).Scan(&cycle)
	if err != nil {
		return err
	}
	if cycle {
		return ErrWorkspaceAccess
	}
	_, err = tx.Exec("INSERT INTO workspace_sources(result,source) VALUES(?,?) ON CONFLICT DO NOTHING", string(out), string(in))
	return err
}

// BindWorkspaceSources добавляет подтверждённые владельцем связи. Не позволяет
// перезаписать прежнюю историю или приписать результат другой версии.
func (s *Store) BindWorkspaceSources(t *APIToken, space string, result WorkspaceRef, sources []WorkspaceRef) error {
	return s.workspaceOwner(t, space, WorkspaceEvent{Operation: "sources.bind"}, func(tx *sql.Tx) error {
		if result.Version == "" || len(sources) == 0 {
			return ErrWorkspaceAccess
		}
		if _, err := resourceVersion(tx, result); err != nil {
			return err
		}
		for _, source := range sources {
			if source.Version == "" {
				return ErrWorkspaceAccess
			}
			if _, err := resourceVersion(tx, source); err != nil {
				return err
			}
			if err := linkVersions(tx, result, source); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) WorkspaceSources(t *APIToken, space string, ref WorkspaceRef) (WorkspaceLineage, error) {
	var result WorkspaceLineage
	err := s.workspaceOwner(t, space, WorkspaceEvent{Operation: "sources.read"}, func(tx *sql.Tx) error {
		if ref.Version == "" {
			current, err := resourceVersion(tx, ref)
			if err != nil {
				return err
			}
			ref = current
		}
		raw, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT result,source FROM workspace_sources WHERE result=? OR source=? ORDER BY result,source`, string(raw), string(raw))
		if err != nil {
			return err
		}
		defer rows.Close()
		result = WorkspaceLineage{Resource: ref, Sources: []WorkspaceRef{}, Dependents: []WorkspaceRef{}}
		for rows.Next() {
			var out, in string
			if err = rows.Scan(&out, &in); err != nil {
				return err
			}
			var other WorkspaceRef
			if out == string(raw) {
				if err = json.Unmarshal([]byte(in), &other); err != nil {
					return err
				}
				result.Sources = append(result.Sources, other)
			} else {
				if err = json.Unmarshal([]byte(out), &other); err != nil {
					return err
				}
				result.Dependents = append(result.Dependents, other)
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if len(result.Sources)+len(result.Dependents) == 0 {
			if _, err = resourceVersion(tx, ref); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return WorkspaceLineage{}, err
	}
	return result, nil
}

func recordSummarySource(tx *sql.Tx, id int64) error {
	k := strconv.FormatInt(id, 10)
	var digest string
	if err := tx.QueryRow("SELECT sha256 FROM attachments WHERE id=?", id).Scan(&digest); err != nil {
		return err
	}
	if digest == "" {
		return nil
	} // Старая запись без известной версии.
	summary, err := resourceVersion(tx, WorkspaceRef{Kind: "summary", Key: k})
	if err != nil {
		return err
	}
	return linkVersions(tx, summary, WorkspaceRef{Kind: "file", Key: k, Version: digest})
}
