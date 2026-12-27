package store

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

type WorkspaceHit struct {
	File  int64 `json:"file,omitempty"`
	Fact  int64 `json:"fact,omitempty"`
	score float64
}

type factCandidate struct {
	id                                   int64
	area, text, created, expires, origin string
	vector                               []byte
}

const factFields = `m.id,m.area,m.text,m.created,m.expires,m.sources,v.vector`
const factSource = ` FROM memories m JOIN memory_areas a ON a.name=m.area AND a.forget=0
 LEFT JOIN memory_vectors v ON v.memory_id=m.id `
const activeFact = `m.status='ok' AND m.replaced=0 AND m.kind='fact'`

func (f *factCandidate) scan(row rowScanner) error {
	return row.Scan(&f.id, &f.area, &f.text, &f.created, &f.expires, &f.origin, &f.vector)
}
func (f factCandidate) version(now time.Time) string {
	if f.expires != "" {
		until, err := time.Parse(time.RFC3339, f.expires)
		if err != nil || !now.Before(until) {
			return ""
		}
	}
	b, err := json.Marshal([]any{f.id, f.area, f.text, f.created, f.expires, f.origin, f.vector})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func grantFact(tx *sql.Tx, account string, r workspace.FactRule) error {
	if !r.Valid() {
		return ErrWorkspaceAccess
	}
	var f factCandidate
	err := f.scan(tx.QueryRow("SELECT "+factFields+factSource+"WHERE "+activeFact+" AND m.id=?", r.Fact))
	if err != nil {
		return ErrWorkspaceAccess
	}
	version := f.version(time.Now())
	if version == "" {
		return ErrWorkspaceAccess
	}
	_, err = tx.Exec("INSERT INTO workspace_facts(account,memory_id,digest,action,effect) VALUES(?,?,?,?,?)", account, r.Fact, version, r.Action, r.Effect)
	return err
}

// Только явные разрешения попадают в набор. Ни общий топ, ни общие
// частоты FTS, ни кэш другой сессии не участвуют даже в ранжировании.
func (s *Store) WorkspaceSearch(t *APIToken, space, query string, similarity func([]byte) float64, related int64) ([]WorkspaceHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if space == "" || related < 0 || (q == "" && similarity == nil && related == 0) {
		return nil, ErrWorkspaceAccess
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	m, bans, err := membership(tx, t, space)
	if err != nil {
		return nil, err
	}
	hits := []WorkspaceHit{}
	if q != "" && related == 0 {
		rows, err := tx.Query(`SELECT r.file_id,f.filename,f.extracted FROM workspace_rules r
   JOIN attachments f ON f.id=r.file_id AND f.sha256=r.digest
   WHERE r.account=? AND r.action='search' AND r.effect='allow' AND r.digest<>''`, m.Account)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var name, body string
			if err = rows.Scan(&id, &name, &body); err != nil {
				rows.Close()
				return nil, err
			}
			rule := workspace.Rule{File: id, Action: workspace.Search, Effect: workspace.Allow}
			if workspace.Decide(m, time.Now(), space, id, workspace.Search, bans, []workspace.Rule{rule}).Effect != workspace.Allow {
				continue
			}
			if strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(body), q) {
				hits = append(hits, WorkspaceHit{File: id, score: 1})
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	sqlText := "SELECT " + factFields + ",r.digest" + factSource + `JOIN workspace_facts r ON r.memory_id=m.id AND r.account=? AND r.action='search' AND r.effect='allow' WHERE ` + activeFact
	if related != 0 {
		sqlText += ` AND EXISTS(SELECT 1 FROM workspace_facts g WHERE g.account=r.account AND g.action='compare' AND g.memory_id=r.memory_id AND g.digest=r.digest AND g.effect='allow')`
	}
	rows, err := tx.Query(sqlText, m.Account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := map[int64]string{}
	now := time.Now()
	for rows.Next() {
		var f factCandidate
		var digest string
		if err = rows.Scan(&f.id, &f.area, &f.text, &f.created, &f.expires, &f.origin, &f.vector, &digest); err != nil {
			return nil, err
		}
		permits := func(a workspace.Action) bool {
			return workspace.DecideFact(m, now, space, bans, workspace.FactRule{Fact: f.id, Action: a, Effect: workspace.Allow}).Effect == workspace.Allow
		}
		if !permits(workspace.Search) || digest == "" || f.version(now) != digest {
			continue
		}
		if related != 0 {
			if permits(workspace.Compare) {
				candidates[f.id] = f.area
			}
			continue
		}
		score := 0.0
		if q != "" && strings.Contains(strings.ToLower(f.text), q) {
			score = 1
		}
		if similarity != nil && len(f.vector) > 0 {
			v := similarity(f.vector)
			if v > score && !math.IsInf(v, 0) {
				score = v
			}
		}
		if score > 0 {
			hits = append(hits, WorkspaceHit{Fact: f.id, score: score})
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if area, ok := candidates[related]; ok {
		// Только соседние факты по одному общему узлу своего раздела.
		// Имена узлов, скрытые рёбра и число всех соседей не выдаются.
		nodes := map[int64]bool{}
		origin, err := factNodes(tx, related, area)
		if err != nil {
			return nil, err
		}
		for _, node := range origin {
			nodes[node] = true
		}
		for id, scope := range candidates {
			if scope != area || id == related {
				continue
			}
			ids, err := factNodes(tx, id, area)
			if err != nil {
				return nil, err
			}
			for _, node := range ids {
				if nodes[node] {
					hits = append(hits, WorkspaceHit{Fact: id, score: 1})
					break
				}
			}
		}
	}
	slices.SortFunc(hits, func(a, b WorkspaceHit) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		if a.File != b.File {
			return cmp.Compare(a.File, b.File)
		}
		return cmp.Compare(a.Fact, b.Fact)
	})
	operation := "search"
	if related != 0 {
		operation = "related"
	}
	event := WorkspaceEvent{Operation: operation, Effect: workspace.Allow}
	if slices.Contains(bans, workspace.Search) || related != 0 && slices.Contains(bans, workspace.Compare) || m.Role == workspace.External {
		event.Effect = workspace.Deny
	}
	if err = logWorkspace(tx, t, m, event); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return hits, nil
}

func factNodes(tx *sql.Tx, id int64, area string) ([]int64, error) {
	rows, err := tx.Query(`SELECT DISTINCT n.id FROM memory_edges e JOIN memory_nodes n ON n.id IN (e.from_id,e.to_id) WHERE e.memory_id=? AND n.area=?`, id, area)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var v int64
		if err = rows.Scan(&v); err != nil {
			return nil, err
		}
		ids = append(ids, v)
	}
	return ids, rows.Err()
}
