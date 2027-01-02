package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Держим только последнюю операцию для пары проект + свойство.
// Сами значения уже есть в истории страниц.
const wikiPropertyBatchSchema = `CREATE TABLE IF NOT EXISTS wiki_property_batches (
 project TEXT NOT NULL, property TEXT NOT NULL, ticket TEXT NOT NULL,
 kind TEXT NOT NULL, fingerprint TEXT NOT NULL, previous TEXT NOT NULL,
 PRIMARY KEY(project,property))`

type WikiTypeRequest struct {
	Action, Project, Key, Kind, Token string
	Confirm                           bool
}

type WikiTypeRow struct {
	ID, Title, Kind, Before, After, Problem string
	Version                                 int64
}

type WikiTypeResult struct {
	Rows             []WikiTypeRow
	Changed, Blocked int
	Token, Undo      string
}

var ErrWikiTypeStale = errors.New("Состав или версии страниц изменились. Обновите список и повторите предпросмотр.")
var ErrWikiTypeInvalid = errors.New("Проверьте свойство, тип и подтверждение операции.")

func wikiTypeFingerprint(req WikiTypeRequest, rows []WikiTypeRow) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode([]string{req.Project, req.Key, req.Kind})
	for _, r := range rows {
		_ = enc.Encode([]any{r.ID, r.Version})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (s *Store) WikiPropertyBatch(req WikiTypeRequest) (result WikiTypeResult, err error) {
	if !wikiBatchKey(req.Key) || !wikiBatchKind(req.Kind) {
		return result, ErrWikiTypeInvalid
	}
	err = s.workTx(func(tx *sql.Tx) error {
		var fingerprint, previous, kind string
		err := tx.QueryRow("SELECT ticket,kind,fingerprint,previous FROM wiki_property_batches WHERE project=? AND property=?", req.Project, req.Key).Scan(&result.Undo, &kind, &fingerprint, &previous)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		undo := req.Action == "undo"
		if undo {
			if !req.Confirm || req.Token == "" || req.Token != result.Undo {
				return ErrWikiTypeStale
			}
			req.Kind = kind
		} else if req.Action != "preview" && req.Action != "apply" {
			return ErrWikiTypeInvalid
		}
		rows, err := tx.Query("SELECT id,title,version,body FROM wiki_pages WHERE project=? AND substr(body,1,3)='---' ORDER BY id", req.Project)
		if err != nil {
			return err
		}
		defer rows.Close()
		edits := map[string]string{}
		for rows.Next() {
			var r WikiTypeRow
			var body string
			if err := rows.Scan(&r.ID, &r.Title, &r.Version, &body); err != nil {
				return err
			}
			next, found := wikiBatchConvert(body, req.Key, req.Kind, &r)
			if !found {
				continue
			}
			if r.Problem != "" {
				result.Blocked++
			} else if next != body {
				edits[r.ID] = next
			}
			result.Rows = append(result.Rows, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		result.Changed = len(edits)
		result.Token = wikiTypeFingerprint(req, result.Rows)
		if !undo && result.Undo != "" {
			last := req
			last.Kind = kind
			if wikiTypeFingerprint(last, result.Rows) != fingerprint {
				result.Undo = ""
			}
		}
		if req.Action == "preview" {
			return nil
		}
		versions := map[string]int64{}
		if undo {
			if result.Token != fingerprint {
				return ErrWikiTypeStale
			}
			if err := json.Unmarshal([]byte(previous), &versions); err != nil {
				return err
			}
			edits = map[string]string{}
			for id, v := range versions {
				var body string
				if err := tx.QueryRow("SELECT body FROM wiki_history WHERE page=? AND version=? AND project=?", id, v, req.Project).Scan(&body); err != nil {
					return ErrWikiTypeStale
				}
				edits[id] = body
			}
		} else {
			if !req.Confirm || req.Token == "" {
				return ErrWikiTypeInvalid
			}
			if req.Token != result.Token {
				return ErrWikiTypeStale
			}
			if result.Blocked != 0 || len(edits) == 0 {
				return ErrWikiTypeInvalid
			}
		}
		// Обычная проверка одной страницы видит ещё не изменённые соседние
		// страницы. Здесь уже проверено всё множество в той же транзакции.
		stamp := time.Now().Unix()
		for i := range result.Rows {
			r := &result.Rows[i]
			body, ok := edits[r.ID]
			if !ok {
				continue
			}
			if undo && versions[r.ID]+1 != r.Version {
				return ErrWikiTypeStale
			}
			if !undo {
				// Для импортированной страницы может не быть первой версии.
				if _, err := tx.Exec("INSERT OR IGNORE INTO wiki_history(page,version,project,title,body,stamp) SELECT id,version,project,title,body,updated FROM wiki_pages WHERE id=?", r.ID); err != nil {
					return err
				}
				versions[r.ID] = r.Version
			}
			res, err := tx.Exec("UPDATE wiki_pages SET body=?,updated=?,version=version+1 WHERE id=? AND version=? AND project=?", body, stamp, r.ID, r.Version, req.Project)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return ErrWikiTypeStale
			}
			r.Version++
		}
		result.Changed = len(edits)
		result.Undo = ""
		if undo {
			_, err = tx.Exec("DELETE FROM wiki_property_batches WHERE project=? AND property=?", req.Project, req.Key)
		} else {
			result.Undo = rand.Text()
			data, errJSON := json.Marshal(versions)
			if errJSON != nil {
				return errJSON
			}
			_, err = tx.Exec("INSERT OR REPLACE INTO wiki_property_batches(project,property,ticket,kind,fingerprint,previous) VALUES(?,?,?,?,?,?)", req.Project, req.Key, result.Undo, req.Kind, wikiTypeFingerprint(req, result.Rows), string(data))
		}
		result.Token = ""
		result.Rows = nil
		return err
	})
	return result, err
}
