package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/google/uuid"
)

const AgendaReserve = "calendar.reserve"

// BusyInterval не содержит ссылок на оригинал, имен или текстовых полей.
// Для отмены достаточно идентификатора и поколения.
type BusyInterval struct {
	Key        string
	Generation int64
	Start, End int64
	Remove     bool
}

func (b BusyInterval) valid() bool {
	if !validID(b.Key) || b.Generation < 1 {
		return false
	}
	if b.Remove {
		return b.Start == 0 && b.End == 0
	}
	return b.Start > 0 && b.End > b.Start && time.Unix(b.End, 0).Year() <= 9999
}

func busyInterval(w AgendaWork) BusyInterval {
	b := BusyInterval{Key: w.Key, Generation: w.Generation, Remove: w.Remove}
	if !w.Remove {
		b.Start = w.Start.Unix()
		b.End = w.End.Unix()
	}
	return b
}

func (f *Federation) allowProfileRequest(dir string, q Request, r FedRule) bool {
	mode := f.s.ProfileMode()
	if q.Operation != AgendaReserve {
		return mode == ProfileNormal && q.Interval == nil
	}
	if mode == ProfileLocal || q.Interval == nil || !q.Interval.valid() || q.Change != nil || q.Query != "" || q.Record != "" || q.Model != "" || q.Resource != "local" || q.Purpose != "agenda" || q.User != "owner" {
		return false
	}
	if dir == "in" {
		return true
	}
	// Проверяем направление и конкретное поколение повторно при отправке.
	// Пакет невозможно составить произвольным вызовом общей формы поручений.
	settings, _, err := f.s.AgendaSettings()
	if err != nil || settings.Mode != ProfileHybrid {
		return false
	}
	var w AgendaWork
	var start, end string
	w.Key = q.Interval.Key
	w.Target = "remote:" + r.ID
	if f.s.db.QueryRow("SELECT source, generation, start_at,end_at,remove FROM agenda_reservations WHERE key=? AND target=?", w.Key, w.Target).Scan(&w.Source, &w.Generation, &start, &end, &w.Remove) != nil {
		return false
	}
	if w.Start, err = time.Parse(time.RFC3339Nano, start); err != nil {
		return false
	}
	if w.End, err = time.Parse(time.RFC3339Nano, end); err != nil {
		return false
	}
	if busyInterval(w) != *q.Interval {
		return false
	}
	for _, route := range settings.Routes {
		if route.From == w.Source && route.To == w.Target {
			return true
		}
	}
	return false
}

// SendBusy сохраняет одну корреляцию на поколение. При неопределённом
// результате повторяет тот же запрос, а после истечения срока создаёт
// попытку с новым сроком и прежним интервалом.
func (f *Federation) SendBusy(ctx context.Context, w AgendaWork) error {
	if !f.Enabled() || !strings.HasPrefix(w.Target, "remote:") || !validID(w.Key) {
		return ErrFederation
	}
	key := strings.TrimPrefix(w.Target, "remote:")
	for _, r := range f.Rules() {
		if r.ID != key || r.Direction != "out" || r.Mode == "deny" || r.Operation != AgendaReserve {
			continue
		}
		return f.sendBusy(ctx, w, r)
	}
	return ErrFederation
}

func (f *Federation) sendBusy(ctx context.Context, w AgendaWork, r FedRule) error {
	now := time.Now().Unix()
	correlation := uuid.NewSHA1(uuid.MustParse(w.Key), []byte(strconv.FormatInt(w.Generation, 10)))
	b := busyInterval(w)
	q := Request{ID: correlation.String(), Correlation: correlation.String(), Group: r.Group, Operation: r.Operation, Version: r.Version, Resource: r.Resource, User: r.User, Purpose: r.Purpose, Class: r.Class, Fields: r.Fields, Interval: &b, Deadline: min(r.Until, now+int64(f.Limit("retention")))}
	if !f.allowProfileRequest("out", q, r) || q.Deadline <= now {
		return ErrFederation
	}
	var previous FedJob
	err := previous.scan(f.s.db.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM federation_requests WHERE direction='out' AND peer=? AND grp=? AND corr=? AND operation=? ORDER BY rowid DESC LIMIT 1", r.Peer, r.Group, q.Correlation, AgendaReserve))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		switch previous.Status {
		case "completed":
			return nil
		case "cancelled", "rejected", "failed", "revoked":
			return ErrFederation
		}
		if previous.Deadline > now && previous.Status != "expired" {
			if previous.Status == "reconciliation_required" {
				if err := f.retryBusy(ctx, previous); err != nil {
					return err
				}
			}
			return ErrFWait
		}
		q.ID = uuid.NewSHA1(correlation, []byte(previous.ID)).String()
	}
	res, err := f.Submit(ctx, r.Peer, q)
	if err != nil {
		return err
	}
	if res.Status == "completed" {
		return nil
	}
	return ErrFWait
}

func (f *Federation) retryBusy(ctx context.Context, j FedJob) error {
	tx, err := f.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !changed(tx.ExecContext(ctx, "UPDATE federation_requests SET status='waiting' WHERE id=? AND status='reconciliation_required' AND deadline>? AND NOT EXISTS(SELECT 1 FROM work_queue WHERE kind=? AND ref=? AND state<>'done')", j.ID, time.Now().Unix(), WorkFederation, j.ID)) {
		return ErrFWait
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM federation_retries WHERE id=?", j.ID); err != nil {
		return err
	}
	if err := enqueueFed(tx, j.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Полная запись и номер поколения фиксируются вместе. Старое поручение не
// восстанавливает снятый резерв, в том числе после перезапуска получателя.
func (f *Federation) applyBusy(ctx context.Context, peer string, q Request) error {
	b := q.Interval
	if b == nil || !b.valid() || !validID(peer) || q.Resource != "local" || !f.Enabled() {
		return ErrFederation
	}
	receipt := f.s.seal(encode(Reply{ID: q.ID, Class: q.Class, Status: "completed"}))
	if !secret.Encrypted(receipt) {
		return ErrFederation
	}
	key := uuid.NewSHA1(uuid.MustParse(peer), []byte(q.Group+"/"+b.Key)).String()
	tx, err := f.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockSettingVersions(tx); err != nil {
		return err
	}
	var ok int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM federation_requests j
 JOIN federation_grants g ON g.id=j.grant_id AND g.revision=j.revision
 JOIN federation_nodes n ON n.id=j.peer
 JOIN federation_memberships m ON m.grp=j.grp AND m.peer=j.peer
 JOIN agents a ON a.name=n.agent AND a.fingerprint=n.cert
 WHERE j.id=? AND j.direction='in' AND j.peer=? AND j.status='running' AND j.deadline>?
 AND g.mode!='deny' AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1 AND m.role='member'
 AND a.state='ok' AND a.role IN ('','житель') AND EXISTS (SELECT 1 FROM json_each(a.allowed) WHERE value='обмен')
 AND COALESCE((SELECT value FROM settings WHERE key=?),?) IN ('normal','hybrid')
 AND COALESCE((SELECT lower(trim(value)) FROM settings WHERE key='agents.federation'),'1') IN ('1','true','on','да')`,
		q.ID, peer, time.Now().Unix(), ProfileMode.Key, ProfileMode.Default).Scan(&ok)
	if err != nil || ok != 1 {
		return ErrFederation
	}
	var seq int64
	var digest string
	hashValue := hash([]byte(encode(b)))
	err = tx.QueryRowContext(ctx, "SELECT generation,digest FROM federation_reservations WHERE key=?", key).Scan(&seq, &digest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if b.Generation < seq || (b.Generation == seq && digest != hashValue) {
		return ErrFConflict
	}
	if b.Generation > seq {
		e := calendar.ReservationEvent(key, "local", time.Unix(b.Start, 0), time.Unix(b.End, 0))
		if err = cacheAgendaEvent(tx, e, b.Remove); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO federation_reservations(key,generation,digest) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET generation=excluded.generation,digest=excluded.digest", key, b.Generation, hashValue); err != nil {
			return err
		}
	}
	if !changed(tx.ExecContext(ctx, "UPDATE federation_requests SET status='completed',result=? WHERE id=? AND status='running'", receipt, q.ID)) {
		return ErrFederation
	}
	return tx.Commit()
}
