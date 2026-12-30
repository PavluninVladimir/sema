package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/embed"
)

func (s *Store) PendingCore(ctx context.Context, model string, limit int) ([]CoreItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,revision,title,substr(body,1,4000) FROM core_items WHERE (model<? OR model>?) AND (expires=0 OR expires>unixepoch()) ORDER BY id DESC LIMIT ?`, model, model, min(max(limit, 1), 32))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoreItem
	for rows.Next() {
		var v CoreItem
		if err = rows.Scan(&v.ID, &v.Revision, &v.Title, &v.Body); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) SaveCoreVector(ctx context.Context, v CoreItem, model string, vector []float32) error {
	return s.SaveCoreBatch(ctx, []CoreItem{v}, model, [][]float32{vector})
}

// CoreFilter is built by the caller from granted capabilities, not from text
// supplied by a module. Chat messages always need an exact chat id.
type CoreFilter struct {
	Sources     []string
	ChatID      string
	Scope       string
	FileProject string // Дополнительное ограничение, никогда не выдаёт права на источник.
}

func (f CoreFilter) predicate() (string, []any) {
	var args []any
	var parts []string
	for _, src := range f.Sources {
		switch src {
		case "chat":
			if f.ChatID != "" {
				parts = append(parts, "(source='chat' AND scope=?)")
				args = append(args, f.ChatID)
			}
		case "mail", "files", "personal", "projects", "calendar", "wiki":
			parts = append(parts, "source=?")
			args = append(args, src)
		}
	}
	if len(parts) == 0 {
		return "0", nil
	}
	p := "(" + strings.Join(parts, " OR ") + ") AND (expires=0 OR expires>unixepoch())"
	if f.Scope != "" {
		p += " AND scope=?"
		args = append(args, f.Scope)
	}
	if f.FileProject != "" {
		p += " AND source='files' AND EXISTS (SELECT 1 FROM project_files pf JOIN personal_projects pp ON pp.id=pf.project JOIN attachments a ON a.id=pf.file_id WHERE pf.project=? AND pf.file_id=CAST(ref AS INTEGER) AND CAST(pf.file_id AS TEXT)=ref)"
		args = append(args, f.FileProject)
	}
	return p, args
}

// SearchCore ranks exact matches first. Vectors are scoped by the full local
// model identity and dimension. Never load all bodies or keep a vector corpus
// in memory. Look up winning text in the same read snapshot.
func (s *Store) SearchCore(ctx context.Context, f CoreFilter, query, model string, vector []float32, limit int) ([]CoreItem, error) {
	q := FTSQuery(clipRunes(query, 512))
	if q == "" && len(vector) == 0 {
		return nil, nil
	}
	where, args := f.predicate()
	if where == "0" {
		return nil, nil
	}
	limit = min(max(limit, 1), 40)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	seen := map[int64]bool{}
	var ids []int64
	if q != "" {
		rows, err := tx.QueryContext(ctx, `SELECT i.id FROM core_fts JOIN core_items i ON i.id=core_fts.rowid WHERE `+where+` AND core_fts MATCH ? ORDER BY rank,i.id DESC LIMIT ?`, append(args, q, limit)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
			seen[id] = true
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	if n := limit - len(ids); n > 0 && len(vector) > 0 && model != "" {
		rows, err := tx.QueryContext(ctx, "SELECT id,vector FROM core_items WHERE "+where+" AND model=? AND length(vector)=?", append(args, model, len(vector)*4)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		type hit struct {
			id    int64
			score float64
		}
		var best []hit
		decoded := make([]float32, len(vector))
		for rows.Next() {
			var id int64
			var b sql.RawBytes
			if err = rows.Scan(&id, &b); err != nil {
				return nil, err
			}
			if seen[id] {
				continue
			}
			for i := range decoded {
				decoded[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
			}
			score := embed.Cosine(vector, decoded)
			if math.IsNaN(score) || score < 0.55 || len(best) == n && score <= best[n-1].score {
				continue
			}
			at := sort.Search(len(best), func(i int) bool { return best[i].score < score })
			best = append(best, hit{})
			copy(best[at+1:], best[at:])
			best[at] = hit{id, score}
			if len(best) > n {
				best = best[:n]
			}
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		for _, v := range best {
			ids = append(ids, v.id)
		}
	}
	out := make([]CoreItem, 0, len(ids))
	for _, id := range ids {
		var v CoreItem
		err = tx.QueryRowContext(ctx, "SELECT id,revision,source,scope,ref,title,body FROM core_items WHERE id=?", id).Scan(&v.ID, &v.Revision, &v.Source, &v.Scope, &v.Ref, &v.Title, &v.Body)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Store) SaveCoreBatch(ctx context.Context, rows []CoreItem, model string, vectors [][]float32) error {
	if model == "" || len(rows) != len(vectors) {
		return errors.New("invalid embedding batch")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "UPDATE core_items SET model=?,vector=? WHERE id=? AND revision=?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, v := range rows {
		if len(vectors[i]) == 0 {
			return errors.New("empty embedding")
		}
		if _, err = stmt.ExecContext(ctx, model, embed.EncodeVec(vectors[i]), v.ID, v.Revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}
