package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/journal"
)

const personalSyncSchema = `
CREATE TABLE IF NOT EXISTS personal_sync_identity(id TEXT PRIMARY KEY NOT NULL);
CREATE TABLE IF NOT EXISTS personal_sync_peers(peer TEXT PRIMARY KEY NOT NULL, replica TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS personal_sync_heads(
 kind TEXT NOT NULL, id TEXT NOT NULL, ref TEXT NOT NULL, digest TEXT NOT NULL, clock TEXT NOT NULL,
 PRIMARY KEY(kind,id,ref)
);
CREATE TABLE IF NOT EXISTS personal_sync_conflicts(
 peer TEXT NOT NULL,kind TEXT NOT NULL,id TEXT NOT NULL,ref TEXT NOT NULL,
 clock TEXT NOT NULL,payload TEXT NOT NULL,created INTEGER NOT NULL DEFAULT(unixepoch()),
 PRIMARY KEY(peer,kind,id,ref,clock)
);`

// Tombstones have no Values. Clocks survive restarts and distinguish a causal
// edit from independent edits to the same record.
type PersonalSyncBatch struct {
	Version int                  `json:"version"`
	Replica string               `json:"replica"`
	Records []PersonalSyncRecord `json:"records"`
}

type PersonalSyncRecord struct {
	Kind   string           `json:"kind"`
	ID     string           `json:"id"`
	Ref    string           `json:"ref,omitempty"`
	Clock  map[string]int64 `json:"clock"`
	Values json.RawMessage  `json:"values,omitempty"`
}

type PersonalSyncResult struct {
	Applied   int `json:"applied"`
	Conflicts int `json:"conflicts"`
}

var ErrPersonalSync = errors.New("неверный пакет личных записей")

type personalSyncKey struct{ kind, id, ref string }

func (r PersonalSyncRecord) key() personalSyncKey { return personalSyncKey{r.Kind, r.ID, r.Ref} }

func (r PersonalSyncRecord) digest() string {
	if len(r.Values) == 0 {
		return ""
	}
	return hash(r.Values)
}

// PersonalSyncPreview reads counts only. The caller must enforce owner access
// and obtain approval before calling ExportPersonalSync or ApplyPersonalSync.
func (s *Store) PersonalSyncPreview(ctx context.Context) (map[string]int, error) {
	out := make(map[string]int, len(personalSyncKinds))
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, kind := range personalSyncKinds {
		rows, err := kind.capture(ctx, tx)
		if err != nil {
			return nil, err
		}
		out[kind.label] = 0
		for _, row := range rows {
			if canExportPersonalSync(row) {
				out[kind.label]++
			}
		}
	}
	return out, tx.Commit()
}

func (s *Store) ExportPersonalSync(ctx context.Context, peer string) (PersonalSyncBatch, error) {
	tx, replica, err := s.beginPersonalSync(ctx, peer)
	if err != nil {
		return PersonalSyncBatch{}, err
	}
	defer tx.Rollback()
	batch := PersonalSyncBatch{Version: 1, Replica: replica}
	records, err := capturePersonalSync(ctx, tx, replica)
	if err != nil {
		return PersonalSyncBatch{}, err
	}
	for _, record := range records {
		if canExportPersonalSync(record) {
			batch.Records = append(batch.Records, record)
		}
	}
	return batch, tx.Commit()
}

func (s *Store) beginPersonalSync(ctx context.Context, peer string) (*sql.Tx, string, error) {
	if !validPersonalSyncID(peer) {
		return nil, "", ErrPersonalSync
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	var replica string
	if _, err = tx.ExecContext(ctx, personalSyncSchema); err == nil {
		// Acquire the write lock before reading any live content, even when the
		// identity already exists. Normal application writes share this lock.
		if _, err = tx.ExecContext(ctx, "INSERT INTO personal_sync_identity SELECT ? WHERE NOT EXISTS(SELECT 1 FROM personal_sync_identity)", rand.Text()); err == nil {
			err = tx.QueryRowContext(ctx, "SELECT id FROM personal_sync_identity").Scan(&replica)
		}
	}
	if err != nil {
		tx.Rollback()
		return nil, "", err
	}
	return tx, replica, nil
}

func capturePersonalSync(ctx context.Context, tx *sql.Tx, replica string) ([]PersonalSyncRecord, error) {
	previous := make(map[personalSyncKey]struct {
		digest string
		clock  map[string]int64
	})
	rows, err := tx.QueryContext(ctx, "SELECT kind,id,ref,digest,clock FROM personal_sync_heads ORDER BY kind,id,ref")
	if err != nil {
		return nil, err
	}
	var keys []personalSyncKey
	for rows.Next() {
		var key personalSyncKey
		var clockJSON, digest string
		var clock map[string]int64
		if err := rows.Scan(&key.kind, &key.id, &key.ref, &digest, &clockJSON); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(clockJSON), &clock); err != nil {
			rows.Close()
			return nil, err
		}
		previous[key] = struct {
			digest string
			clock  map[string]int64
		}{digest, clock}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var records []PersonalSyncRecord
	for _, kind := range personalSyncKinds {
		current, err := kind.capture(ctx, tx)
		if err != nil {
			return nil, err
		}
		records = append(records, current...)
	}
	seen := make(map[personalSyncKey]bool, len(records))
	for _, record := range records {
		seen[record.key()] = true
	}
	for _, key := range keys {
		if !seen[key] {
			records = append(records, PersonalSyncRecord{Kind: key.kind, ID: key.id, Ref: key.ref})
		}
	}
	for i := range records {
		record := &records[i]
		old := previous[record.key()]
		record.Clock = old.clock
		if old.clock != nil && old.digest == record.digest() {
			continue
		}
		if record.Clock == nil {
			record.Clock = make(map[string]int64)
		}
		record.Clock[replica]++
		if err := savePersonalSyncHead(ctx, tx, *record); err != nil {
			return nil, err
		}
	}
	return records, nil
}

func savePersonalSyncHead(ctx context.Context, tx *sql.Tx, r PersonalSyncRecord) error {
	clock, err := json.Marshal(r.Clock)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO personal_sync_heads(kind,id,ref,digest,clock) VALUES(?,?,?,?,?)
	ON CONFLICT(kind,id,ref) DO UPDATE SET digest=excluded.digest,clock=excluded.clock`,
		r.Kind, r.ID, r.Ref, r.digest(), string(clock))
	return err
}

func validPersonalSyncID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 256 && !strings.ContainsRune(id, 0)
}

func validPersonalSyncReplica(id string) bool {
	return len(id) == 26 && strings.IndexFunc(id, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '2' || r > '7')
	}) < 0
}

func personalSyncPlain(value string) bool { return journal.Mask(value, nil) == value }

func validatePersonalSync(batch PersonalSyncBatch) ([]personalSyncChange, error) {
	if batch.Version != 1 || !validPersonalSyncReplica(batch.Replica) || len(batch.Records) > 50000 {
		return nil, ErrPersonalSync
	}
	seen := make(map[personalSyncKey]bool, len(batch.Records))
	var changes []personalSyncChange
	for _, record := range batch.Records {
		kind := personalSyncKindFor(record.Kind)
		if kind == nil || !validPersonalSyncID(record.ID) || seen[record.key()] ||
			(kind.link() && !validPersonalSyncID(record.Ref)) || (!kind.link() && record.Ref != "") ||
			len(record.Clock) == 0 || len(record.Clock) > 128 ||
			!personalSyncPlain(record.ID) || !personalSyncPlain(record.Ref) {
			return nil, ErrPersonalSync
		}
		seen[record.key()] = true
		for node, version := range record.Clock {
			if !validPersonalSyncReplica(node) || version < 1 || version >= 1<<62 {
				return nil, ErrPersonalSync
			}
		}
		values, err := kind.decode(record.Values)
		if err != nil {
			return nil, err
		}
		if values != nil {
			record.Values, err = json.Marshal(values)
			if err != nil {
				return nil, err
			}
		}
		record.Clock = maps.Clone(record.Clock)
		changes = append(changes, personalSyncChange{record, kind, values})
	}
	return changes, nil
}

func samePersonalSyncValue(a, b PersonalSyncRecord) bool { return bytes.Equal(a.Values, b.Values) }

// Dominance means that a has observed every edit that b has observed.
func personalSyncDominates(a, b map[string]int64) bool {
	for node, value := range b {
		if a[node] < value {
			return false
		}
	}
	return true
}

func bindPersonalSyncPeer(ctx context.Context, tx *sql.Tx, peer, replica string) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO personal_sync_peers VALUES(?,?) ON CONFLICT(peer) DO NOTHING", peer, replica); err != nil {
		return err
	}
	var bound string
	if err := tx.QueryRowContext(ctx, "SELECT replica FROM personal_sync_peers WHERE peer=?", peer).Scan(&bound); err != nil {
		return err
	}
	if bound != replica {
		return fmt.Errorf("%w: узел сменил идентификатор базы", ErrPersonalSync)
	}
	return nil
}
