package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
)

const fullProfilePersonalOwnershipSchema = `
CREATE TABLE IF NOT EXISTS full_profile_personal_ownership(
 kind TEXT NOT NULL, id TEXT NOT NULL, ref TEXT NOT NULL, peer TEXT NOT NULL, binding TEXT NOT NULL,
 PRIMARY KEY(kind,id,ref)
);`

func profilePersonalProofKey(record PersonalSyncRecord) string {
	key, _ := json.Marshal([]string{record.Kind, record.ID, record.Ref})
	return "personal-proof/" + base64.RawURLEncoding.EncodeToString(key)
}

// FullProfilePersonalProof описывает только фактические строки. Версии
// экранов, локальные номера проекта и векторные часы в сравнение не входят.
func (s *Store) FullProfilePersonalProof() (map[string]string, error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	proof := make(map[string]string)
	for _, kind := range personalSyncKinds {
		records, err := kind.capture(ctx, tx)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			proof[profilePersonalProofKey(record)] = record.digest()
		}
	}
	return proof, nil
}

func (s *Store) CaptureOwnedPersonalProfile(peer, binding string) error {
	if s.IsSourceDesk() || peer == "" || binding == "" {
		return ErrFederation
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := captureOwnedPersonalProfile(tx, profileCopyOwner{peer, binding}); err != nil {
		return err
	}
	return tx.Commit()
}

func captureOwnedPersonalProfile(tx *sql.Tx, owner profileCopyOwner) ([]PersonalSyncRecord, error) {
	if _, err := tx.Exec(personalSyncSchema + fullProfilePersonalOwnershipSchema); err != nil {
		return nil, err
	}
	var remote string
	err := tx.QueryRow("SELECT replica FROM personal_sync_peers WHERE peer=?", owner.peer).Scan(&remote)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var replica string
	if err := tx.QueryRow("SELECT id FROM personal_sync_identity").Scan(&replica); err != nil {
		return nil, err
	}
	records, err := capturePersonalSync(ctx, tx, replica)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if len(record.Values) == 0 || len(record.Clock) != 1 || record.Clock[remote] <= 0 {
			continue
		}
		// Единственный автор в часах — привязанная исходная реплика.
		// mergePersonalSync никогда не отбрасывает уже известные местные часы.
		if _, err := tx.Exec(`INSERT INTO full_profile_personal_ownership(kind,id,ref,peer,binding) VALUES(?,?,?,?,?)
 ON CONFLICT(kind,id,ref) DO NOTHING`, record.Kind, record.ID, record.Ref, owner.peer, owner.binding); err != nil {
			return nil, err
		}
	}
	return records, nil
}

func profilePersonalCleanupPlan(tx *sql.Tx, owner profileCopyOwner, expected map[string]string) ([]personalSyncChange, error) {
	records, err := captureOwnedPersonalProfile(tx, owner)
	if err != nil {
		return nil, err
	}
	var plan []personalSyncChange
	for _, record := range records {
		var owned bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM full_profile_personal_ownership
 WHERE kind=? AND id=? AND ref=? AND peer=? AND binding=?)`,
			record.Kind, record.ID, record.Ref, owner.peer, owner.binding).Scan(&owned); err != nil {
			return nil, err
		}
		if !owned {
			continue
		}
		if record.digest() != expected[profilePersonalProofKey(record)] {
			return nil, ErrFullProfileOwnership
		}
		kind := personalSyncKindFor(record.Kind)
		if kind == nil {
			return nil, ErrFullProfileOwnership
		}
		plan = append(plan, personalSyncChange{PersonalSyncRecord: record, kind: kind})
	}
	sort.SliceStable(plan, func(i, j int) bool { return personalSyncOrder(plan[i]) < personalSyncOrder(plan[j]) })
	return plan, nil
}

func applyProfilePersonalCleanup(tx *sql.Tx, plan []personalSyncChange) error {
	ctx := context.Background()
	for len(plan) != 0 {
		unready := plan[:0]
		for _, change := range plan {
			if err := change.remove(ctx, tx); personalSyncConstraint(err) {
				unready = append(unready, change)
				continue
			} else if err != nil {
				return err
			}
			// Удаление серверной копии не должно породить отметку об удалении
			// исходной записи. Отдельный канал закрывается до этой транзакции.
			if _, err := tx.Exec("DELETE FROM personal_sync_heads WHERE kind=? AND id=? AND ref=?",
				change.Kind, change.ID, change.Ref); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM full_profile_personal_ownership WHERE kind=? AND id=? AND ref=?",
				change.Kind, change.ID, change.Ref); err != nil {
				return err
			}
		}
		if len(unready) == len(plan) {
			return ErrFullProfileOwnership
		}
		plan = unready
	}
	return nil
}
