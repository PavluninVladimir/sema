package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
	"github.com/google/uuid"
)

type transferIntentRow struct {
	TransferIntent
	TransferVersion
	receipt string
}

func transferOwner(tx *sql.Tx, token *APIToken, space string, edit bool) (workspace.Membership, error) {
	m, blocked, err := membership(tx, token, space)
	if err != nil || space == "" || m.Role != workspace.Owner ||
		edit && (slices.Contains(blocked, workspace.Save) || slices.Contains(blocked, workspace.Edit)) {
		return workspace.Membership{}, ErrWorkspaceAccess
	}
	return m, nil
}

func startTransferWrite(s *Store) (*sql.Tx, error) {
	tx, err := s.db.Begin()
	if err == nil {
		err = lockSettingVersions(tx)
		if err != nil {
			_ = tx.Rollback()
		}
	}
	return tx, err
}

func (s *Store) CreateTransferIntent(token *APIToken, space, source string, sections []string) (TransferIntent, error) {
	var out TransferIntent
	if source == space || !transferWorkspaceID.MatchString(source) || !validTransferSections(sections) {
		return out, ErrTransferInvalid
	}
	tx, err := startTransferWrite(s)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err := transferOwner(tx, token, space, true); err != nil {
		return out, err
	}
	if mode, err := transferMode(tx); err != nil || mode != ProfileNormal {
		return out, ErrWorkspaceAccess
	}
	out = TransferIntent{
		TransferIdentity: TransferIdentity{ID: uuid.NewString(), Source: source, Destination: space},
		Sections:         orderedTransferSections(sections),
		Expires:          time.Now().UTC().Add(TransferTTL),
		State:            "prepared",
	}
	_, err = tx.Exec("INSERT INTO transfer_intents(id,owner,source,destination,sections,expires,state) VALUES(?,?,?,?,?,?,?)",
		out.ID, token.ID, source, space, encode(out.Sections), out.Expires.Format(time.RFC3339Nano), out.State)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func readTransferIntent(tx *sql.Tx, owner int64, space, id string) (transferIntentRow, error) {
	var r transferIntentRow
	var sections, expires string
	if !validID(id) {
		return r, ErrTransferInvalid
	}
	r.ID, r.Destination = id, space
	err := tx.QueryRow("SELECT source,sections,expires,state,revision,digest,receipt FROM transfer_intents WHERE id=? AND destination=? AND owner=?", id, space, owner).
		Scan(&r.Source, &sections, &expires, &r.State, &r.Revision, &r.Digest, &r.receipt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrWorkspaceAccess
	}
	if err != nil {
		return r, err
	}
	r.Expires, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(sections), &r.Sections); err != nil {
		return r, err
	}
	if (r.State == "prepared" || r.State == "confirmed") && !time.Now().Before(r.Expires) {
		r.State = "expired"
	}
	return r, nil
}

func (r transferIntentRow) result() (TransferReceipt, error) {
	out := TransferReceipt{TransferIntent: r.TransferIntent}
	if r.receipt != "" {
		if err := json.Unmarshal([]byte(r.receipt), &out); err != nil {
			return out, err
		}
	}
	out.State = r.State
	return out, nil
}

func (s *Store) TransferStatus(token *APIToken, space, id string) (TransferReceipt, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return TransferReceipt{}, err
	}
	defer tx.Rollback()
	if _, err := transferOwner(tx, token, space, false); err != nil {
		return TransferReceipt{}, err
	}
	r, err := readTransferIntent(tx, token.ID, space, id)
	if err != nil {
		return TransferReceipt{}, err
	}
	return r.result()
}

func (s *Store) ConfirmTransfer(token *APIToken, space, id string, v TransferVersion) (TransferReceipt, error) {
	var out TransferReceipt
	if !validID(v.Revision) || !validHash(v.Digest) {
		return out, ErrTransferInvalid
	}
	tx, err := startTransferWrite(s)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err := transferOwner(tx, token, space, true); err != nil {
		return out, err
	}
	if mode, err := transferMode(tx); err != nil || mode != ProfileNormal {
		return out, ErrWorkspaceAccess
	}
	r, err := readTransferIntent(tx, token.ID, space, id)
	if err != nil {
		return out, err
	}
	if r.State == "cancelled" {
		return out, ErrWorkspaceAccess
	}
	if r.State == "expired" {
		return out, ErrTransferExpired
	}
	if r.State != "prepared" {
		if (r.State == "confirmed" || r.State == "applied") && r.TransferVersion == v {
			return r.result()
		}
		return out, ErrTransferConflict
	}
	if _, err := tx.Exec("UPDATE transfer_intents SET state='confirmed',revision=?,digest=? WHERE id=?", v.Revision, v.Digest, id); err != nil {
		return out, err
	}
	r.State = "confirmed"
	out, err = r.result()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) CancelTransfer(token *APIToken, space, id string) error {
	tx, err := startTransferWrite(s)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := transferOwner(tx, token, space, false); err != nil {
		return err
	}
	r, err := readTransferIntent(tx, token.ID, space, id)
	if err != nil {
		return err
	}
	if r.State == "cancelled" || r.State == "expired" {
		return nil
	}
	if r.State != "prepared" && r.State != "confirmed" {
		return ErrTransferConflict
	}
	if _, err := tx.Exec("UPDATE transfer_intents SET state='cancelled' WHERE id=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApplyTransfer(token *APIToken, space, id string, b TransferBundle, filter TransferTextFilter) (TransferReceipt, error) {
	var out TransferReceipt
	tx, err := startTransferWrite(s)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	m, err := transferOwner(tx, token, space, true)
	if err != nil {
		return out, err
	}
	if mode, err := transferMode(tx); err != nil || mode != ProfileNormal {
		return out, ErrWorkspaceAccess
	}
	r, err := readTransferIntent(tx, token.ID, space, id)
	if err != nil {
		return out, err
	}
	if r.State == "cancelled" {
		return out, ErrWorkspaceAccess
	}
	if r.State == "expired" {
		return out, ErrTransferExpired
	}
	if b.applyRequestSize() > TransferMaxBytes {
		return out, ErrTransferLarge
	}
	if r.TransferIdentity != b.TransferIdentity || r.TransferVersion != b.TransferVersion ||
		!slices.Equal(r.Sections, b.Sections) || b.Digest != b.digest() {
		return out, ErrTransferConflict
	}
	if r.State == "applied" {
		return r.result()
	}
	if r.State != "confirmed" {
		return out, ErrTransferConflict
	}
	out.TransferIntent = r.TransferIntent
	if err := importTransfer(tx, &out, b, filter); err != nil {
		return TransferReceipt{}, err
	}
	// Право и срок проверяются повторно в той же транзакции перед фиксацией.
	if !time.Now().Before(r.Expires) {
		return TransferReceipt{}, ErrTransferExpired
	}
	if _, err = transferOwner(tx, token, space, true); err != nil {
		return TransferReceipt{}, err
	}
	out.State = "applied"
	if _, err := tx.Exec("UPDATE transfer_intents SET state='applied',receipt=? WHERE id=?", encode(out), id); err != nil {
		return TransferReceipt{}, err
	}
	if err := logWorkspace(tx, token, m, WorkspaceEvent{Operation: "transfer_apply", Effect: workspace.Allow}); err != nil {
		return TransferReceipt{}, err
	}
	return out, tx.Commit()
}

func (s *Store) RollbackTransfer(token *APIToken, space, id string) (TransferReceipt, error) {
	var out TransferReceipt
	tx, err := startTransferWrite(s)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	m, err := transferOwner(tx, token, space, true)
	if err != nil {
		return out, err
	}
	r, err := readTransferIntent(tx, token.ID, space, id)
	if err != nil {
		return out, err
	}
	if r.State == "rolled_back" {
		return r.result()
	}
	if r.State != "applied" {
		return out, ErrTransferConflict
	}
	if err := undoTransfer(tx, id); err != nil {
		return out, err
	}
	if _, err := tx.Exec("UPDATE transfer_intents SET state='rolled_back' WHERE id=?", id); err != nil {
		return out, err
	}
	if err := logWorkspace(tx, token, m, WorkspaceEvent{Operation: "transfer_rollback", Effect: workspace.Allow}); err != nil {
		return out, err
	}
	r.State = "rolled_back"
	out, err = r.result()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
