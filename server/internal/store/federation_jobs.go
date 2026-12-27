package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/google/uuid"
	"strconv"
	"strings"
	"time"
)

type FedJob struct {
	ID, Correlation, Peer, Group, Direction, Operation, Digest, Grant, Revision, Status string
	Deadline                                                                            int64
	Cost                                                                                int
}
type FedAudit struct {
	At                                          int64
	Peer, Group, Correlation, Operation, Status string
	Cost, Bytes, Delay                          int
}

const jobColumns = "id,corr,peer,grp,direction,operation,digest,grant_id,revision,status,deadline,cost"

func (j *FedJob) scan(row rowScanner) error {
	return row.Scan(&j.ID, &j.Correlation, &j.Peer, &j.Group, &j.Direction, &j.Operation, &j.Digest, &j.Grant, &j.Revision, &j.Status, &j.Deadline, &j.Cost)
}
func (f *Federation) job(id string) (FedJob, Request, error) {
	var j FedJob
	var q Request
	if j.scan(f.s.db.QueryRow("SELECT "+jobColumns+" FROM federation_requests WHERE id=?", id)) != nil {
		return j, q, ErrFederation
	}
	var b string
	if f.s.db.QueryRow("SELECT body FROM federation_requests WHERE id=?", id).Scan(&b) != nil || json.Unmarshal([]byte(f.s.open(b)), &q) != nil || hash([]byte(encode(q))) != j.Digest {
		return j, q, ErrFederation
	}
	return j, q, nil
}
func (f *Federation) log(q Request, peer, status string, cost int, t time.Time) {
	if !validID(peer) {
		peer = ""
	}
	if !validID(q.Group) {
		q.Group = ""
	}
	if !validID(q.Correlation) {
		q.Correlation = ""
	}
	if _, known := f.capability(q.Operation); !known && q.Operation != "ui" {
		q.Operation = "unknown"
	}
	_, _ = f.s.db.Exec("INSERT INTO federation_audit(stamp,peer,grp,corr,operation,status,cost,bytes,delay) VALUES(?,?,?,?,?,?,?,?,?)", time.Now().Unix(), peer, q.Group, q.Correlation, q.Operation, status, cost, len(encode(q)), time.Since(t).Milliseconds())
}
func enqueueFed(tx *sql.Tx, id string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := tx.Exec("INSERT INTO work_queue(kind,ref,created,updated) VALUES(?,?,?,?)", WorkFederation, id, now, now)
	return err
}
func (f *Federation) Accept(ctx context.Context, peer string, q Request) (Reply, error) {
	return f.submit(ctx, peer, "in", q)
}
func (f *Federation) Submit(ctx context.Context, peer string, q Request) (Reply, error) {
	self, e := f.Identity()
	if e != nil {
		return Reply{}, e
	}
	if len(q.Path) == 0 {
		q.Path = []string{self.ID}
	}
	if q.ID == "" {
		q.ID = uuid.NewString()
	}
	if q.Correlation == "" {
		q.Correlation = uuid.NewString()
	}
	return f.submit(ctx, peer, "out", q)
}
func (f *Federation) submit(ctx context.Context, peer, dir string, q Request) (out Reply, err error) {
	start := time.Now()
	defer func() {
		if err != nil {
			f.log(q, peer, "denied", 0, start)
		}
	}()
	r, e := f.authorize(peer, dir, q)
	if e != nil {
		return out, e
	}
	plain := encode(q)
	digest := hash([]byte(plain))
	body := f.s.seal(plain)
	if !secret.Encrypted(body) {
		return out, ErrFederation
	}
	status := "queued"
	if r.Mode == "ask" {
		status = "awaiting_confirmation"
	}
	tx, e := f.s.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	result, e := tx.Exec("INSERT INTO federation_requests("+jobColumns+",body,stamp) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", q.ID, q.Correlation, peer, q.Group, dir, q.Operation, digest, r.ID, r.Revision, status, q.Deadline, q.Cost, body, start.Unix())
	if e != nil {
		return out, e
	}
	if !changed(result, nil) {
		tx.Rollback()
		j, _, e := f.job(q.ID)
		if e != nil || j.Peer != peer || j.Direction != dir || j.Digest != digest || j.Revision != r.Revision {
			return out, ErrFConflict
		}
		if q.Operation == AgendaReserve && dir == "in" && j.Status == "reconciliation_required" {
			if err := f.retryBusy(ctx, j); err != nil && !errors.Is(err, ErrFWait) {
				return out, err
			}
		}
		return f.Result(q.ID)
	}
	if q.Operation == AgendaReserve && dir == "in" {
		var refused string
		err := tx.QueryRowContext(ctx, "SELECT status FROM federation_requests WHERE corr=? AND direction='in' AND peer=? AND grp=? AND operation=? AND status IN ('rejected','cancelled') LIMIT 1", q.Correlation, peer, q.Group, q.Operation).Scan(&refused)
		if err == nil {
			return Reply{ID: q.ID, Status: refused}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
	}
	if status == "queued" {
		if !debit(tx, r.ID, r.Revision, q.Cost) {
			return out, ErrFederation
		}
		if e = enqueueFed(tx, q.ID); e != nil {
			return out, e
		}
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	f.log(q, peer, status, 0, start)
	if status == "awaiting_confirmation" && f.Notify != nil {
		f.Notify("Нужно подтверждение поручения")
	}
	return Reply{ID: q.ID, Status: status}, nil
}
func debit(tx *sql.Tx, id, rev string, cost int) bool {
	return changed(tx.Exec("UPDATE federation_grants SET remaining=remaining-1,balance=balance-? WHERE id=? AND revision=? AND mode!='deny' AND remaining>0 AND balance>=?", cost, id, rev, cost))
}
func (f *Federation) Approve(id, digest string, yes bool) error {
	j, q, e := f.job(id)
	if e != nil || j.Status != "awaiting_confirmation" || digest != j.Digest {
		return ErrFederation
	}
	r, e := f.authorize(j.Peer, j.Direction, q)
	if e != nil || r.Revision != j.Revision {
		return ErrFederation
	}
	tx, e := f.s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	status := "rejected"
	if yes {
		status = "queued"
		if !debit(tx, r.ID, r.Revision, q.Cost) {
			return ErrFederation
		}
		if e = enqueueFed(tx, id); e != nil {
			return e
		}
	}
	if !changed(tx.Exec("UPDATE federation_requests SET status=? WHERE id=? AND status='awaiting_confirmation' AND digest=? AND revision=? AND deadline>?", status, id, digest, r.Revision, time.Now().Unix())) {
		return ErrFederation
	}
	return tx.Commit()
}
func (f *Federation) Cancel(id string) error {
	if !changed(f.s.db.Exec("UPDATE federation_requests SET status=CASE WHEN status='running' AND operation<>? THEN 'reconciliation_required' ELSE 'cancelled' END WHERE id=? AND (status IN ('queued','running','awaiting_confirmation','waiting') OR (operation=? AND status='reconciliation_required'))", AgendaReserve, id, AgendaReserve)) {
		return ErrFederation
	}
	f.mu.Lock()
	for _, m := range f.live {
		if cancel := m[id]; cancel != nil {
			cancel()
		}
	}
	f.mu.Unlock()
	if j, _, e := f.job(id); e == nil && j.Direction == "out" {
		if p, e := f.peer(j.Peer); e == nil && p.Active() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if ack, err := f.exchange(ctx, p, FedMessage{Operation: "cancel", Request: Request{ID: id}}); j.Operation != AgendaReserve && (err != nil || ack.ID != id || ack.Status != "cancelled") {
				_, _ = f.s.db.Exec("UPDATE federation_requests SET status='reconciliation_required' WHERE id=? AND status='cancelled'", id)
			}
		}
	}
	return nil
}
func (f *Federation) Result(id string) (Reply, error) {
	j, q, e := f.job(id)
	if e != nil {
		return Reply{}, e
	}
	r, e := f.authorize(j.Peer, j.Direction, q)
	if e != nil || r.Revision != j.Revision {
		return Reply{}, ErrFederation
	}
	out := Reply{ID: id, Status: j.Status}
	if j.Status == "completed" {
		var b string
		if f.s.db.QueryRow("SELECT result FROM federation_requests WHERE id=? AND status='completed' AND revision=?", id, r.Revision).Scan(&b) != nil || Strict([]byte(f.s.open(b)), &out, 12) != nil || !f.validOutput(q, out, r.Bytes) {
			return Reply{}, ErrFederation
		}
	}
	return out, nil
}
func (f *Federation) validOutput(q Request, out Reply, max int) bool {
	if out.Class != q.Class || out.ID != q.ID || out.Status != "completed" || len(encode(out)) > max || len(out.Items) > 50 || out.Result != "" || len(out.Catalog) != 0 {
		return false
	}
	for _, v := range out.Items {
		if v.ID != "" {
			return false
		}
		switch q.Fields[0] {
		case "count":
			if v.Count == nil || *v.Count < 0 || v.Text != "" || v.Title != "" || len(out.Items) != 1 {
				return false
			}
		case "title":
			if v.Text != "" || v.Count != nil || f.Safe == nil || !f.Safe(v.Title) {
				return false
			}
		case "text":
			if v.Title != "" || v.Count != nil || f.Safe == nil || !f.Safe(v.Text) {
				return false
			}
		default:
			return false
		}
	}
	return q.Fields[0] != "count" || len(out.Items) == 1
}

var ErrFWait = errors.New("ожидание ответа узла")

func (f *Federation) Run(ctx context.Context, id string) error {
	j, q, e := f.job(id)
	if e != nil {
		return nil
	}
	if j.Status == "running" && q.Operation != AgendaReserve {
		_, _ = f.s.db.Exec("UPDATE federation_requests SET status='reconciliation_required' WHERE id=? AND status='running'", id)
		return nil
	}
	recoverAgenda := q.Operation == AgendaReserve && (j.Status == "running" || (j.Direction == "in" && j.Status == "reconciliation_required"))
	if j.Status != "queued" && j.Status != "waiting" && !recoverAgenda {
		return nil
	}
	if q.Deadline <= time.Now().Unix() {
		_, _ = f.s.db.Exec("UPDATE federation_requests SET status='expired' WHERE id=? AND status=?", id, j.Status)
		return nil
	}
	if !f.Enabled() {
		return ErrFWait
	}
	r, e := f.authorize(j.Peer, j.Direction, q)
	if e != nil || r.Revision != j.Revision {
		_, _ = f.s.db.Exec("UPDATE federation_requests SET status='revoked' WHERE id=? AND status=?", id, j.Status)
		return nil
	}
	c, leave, e := f.enter(ctx, j.Peer, id)
	if e != nil {
		return ErrFWait
	}
	defer leave()
	c, cancel := context.WithDeadline(c, time.Unix(j.Deadline, 0))
	defer cancel()
	if !changed(f.s.db.Exec("UPDATE federation_requests SET status='running' WHERE id=? AND status=? AND EXISTS(SELECT 1 FROM federation_grants WHERE id=? AND revision=?)", id, j.Status, r.ID, r.Revision)) {
		return nil
	}
	start := time.Now()
	var result Reply
	if j.Direction == "out" {
		p, err := f.peer(j.Peer)
		if err != nil {
			return ErrFederation
		}
		result, e = f.exchange(c, p, FedMessage{Operation: "rpc", Request: q})
		if e != nil {
			var failures int
			if f.s.db.QueryRow("INSERT INTO federation_retries VALUES(?,1) ON CONFLICT(id) DO UPDATE SET failures=failures+1 RETURNING failures", id).Scan(&failures) != nil || failures >= f.Limit("attempts") {
				_, _ = f.s.db.Exec("UPDATE federation_requests SET status='reconciliation_required' WHERE id=? AND status='running'", id)
				return nil
			}
		}
		if e != nil || result.Status == "queued" || result.Status == "running" || result.Status == "awaiting_confirmation" ||
			(q.Operation == AgendaReserve && (result.Status == "waiting" || result.Status == "reconciliation_required")) {
			if changed(f.s.db.Exec("UPDATE federation_requests SET status='waiting' WHERE id=? AND status='running'", id)) {
				return ErrFWait
			}
			return nil
		}
	} else {
		result, e = f.execute(c, q, j.Peer)
		if q.Operation == AgendaReserve && e == nil {
			f.log(q, j.Peer, "completed", j.Cost, start)
			return nil
		}
	}
	status := "completed"
	sealed := ""
	current, ok := f.authorize(j.Peer, j.Direction, q)
	if ok != nil || r.Revision != current.Revision || c.Err() != nil {
		status = "revoked"
	} else if q.Operation == AgendaReserve && j.Direction == "out" && result.ID == id &&
		(result.Status == "rejected" || result.Status == "cancelled" || result.Status == "expired") {
		status = result.Status
	} else if e != nil || !f.validOutput(q, result, r.Bytes) {
		status = "failed"
	} else {
		sealed = f.s.seal(encode(result))
		if !secret.Encrypted(sealed) {
			status = "failed"
			sealed = ""
		}
	}
	if !changed(f.s.db.Exec("UPDATE federation_requests SET status=?,result=? WHERE id=? AND status='running'", status, sealed, id)) {
		return nil
	}
	f.log(q, j.Peer, status, j.Cost, start)
	return nil
}
func (f *Federation) execute(ctx context.Context, q Request, peer string) (Reply, error) {
	out := Reply{ID: q.ID, Class: q.Class, Status: "completed"}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if q.Change != nil {
		return out, f.apply(peer, q)
	}
	var rows *sql.Rows
	var err error
	switch q.Operation {
	case AgendaReserve:
		return out, f.applyBusy(ctx, peer, q)
	case "tasks.count":
		var count int
		err = f.s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE chat_id=? AND system='' AND root=0", q.Resource).Scan(&count)
		out.Items = []Projection{{Count: &count}}
		return out, err
	case "tasks.search", "tasks.get":
		rows, err = f.s.db.QueryContext(ctx, "SELECT title FROM tasks WHERE chat_id=? AND system='' AND root=0 AND (?='tasks.search' OR id=?) AND instr(lower(title),lower(?))>0 ORDER BY id LIMIT 50", q.Resource, q.Operation, q.Record, q.Query)
	case "memory.search", "memory.get":
		rows, err = f.s.db.QueryContext(ctx, "SELECT text FROM memories WHERE area=? AND status='ok' AND replaced=0 AND confirmed=1 AND kind IN ('fact','lesson') AND (expires='' OR expires>?) AND (?='memory.search' OR id=?) AND instr(lower(text),lower(?))>0 ORDER BY id DESC LIMIT 50", q.Resource, time.Now().UTC().Format(time.RFC3339), q.Operation, q.Record, q.Query)
	case "tasks.create":
		chat, e := strconv.ParseInt(q.Resource, 10, 64)
		if e != nil || chat <= 0 || strings.TrimSpace(q.Query) == "" {
			return out, ErrFederation
		}
		t := Task{Title: q.Query, ChatID: chat, Kind: "prompt", Enabled: false, Origin: "federation", Ref: q.ID}
		err = f.s.CreateTask(&t)
		out.Items = []Projection{{Title: q.Query}}
		return out, err
	case "model.count":
		if f.Model == nil {
			return out, ErrFederation
		}
		text, e := f.Model(ctx, q.Model, q.Query)
		if e != nil {
			return out, e
		}
		n, e := strconv.Atoi(strings.TrimSpace(text))
		if e != nil || n < 0 || strconv.Itoa(n) != strings.TrimSpace(text) {
			return out, ErrFederation
		}
		out.Items = []Projection{{Count: &n}}
		return out, nil
	default:
		if cap, ok := f.capability(q.Operation); ok && cap.Method == "describe" {
			out.Items = []Projection{{Title: cap.Name}}
			return out, nil
		}
		return out, ErrFederation
	}
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			return out, err
		}
		if q.Fields[0] == "title" {
			out.Items = append(out.Items, Projection{Title: v})
		} else {
			out.Items = append(out.Items, Projection{Text: v})
		}
	}
	return out, rows.Err()
}
func (f *Federation) Reconcile(id string) error {
	j, q, e := f.job(id)
	if e != nil || j.Status != "reconciliation_required" {
		return ErrFederation
	}
	if j.Direction == "out" {
		if q.Operation == AgendaReserve {
			r, err := f.authorize(j.Peer, j.Direction, q)
			if err != nil || r.Revision != j.Revision {
				return ErrFederation
			}
		}
		p, e := f.peer(j.Peer)
		if e != nil || !p.Active() {
			return ErrFederation
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		reply, e := f.exchange(ctx, p, FedMessage{Operation: "status", Request: Request{ID: id}, Token: j.Digest})
		r, err := f.authorize(j.Peer, j.Direction, q)
		if e != nil || err != nil || reply.ID != id || r.Revision != j.Revision {
			return ErrFederation
		}
		result := ""
		switch reply.Status {
		case "completed":
			if !f.validOutput(q, reply, r.Bytes) {
				return ErrFederation
			}
			result = f.s.seal(encode(reply))
			if !secret.Encrypted(result) {
				return ErrFederation
			}
		case "effect_confirmed", "cancelled", "failed", "rejected":
		default:
			return ErrFWait
		}
		if !changed(f.s.db.Exec("UPDATE federation_requests SET result=?,status=? WHERE id=? AND status='reconciliation_required' AND revision=?", result, reply.Status, id, r.Revision)) {
			return ErrFederation
		}
		return nil
	}
	if q.Operation == AgendaReserve {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return f.Run(ctx, id)
	}
	if q.Operation != "tasks.create" {
		return ErrFederation
	}
	var count int
	if err := f.s.db.QueryRow("SELECT COUNT(*) FROM tasks WHERE origin='federation' AND ref=?", id).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("результат не установлен, повтор заблокирован")
	}
	_, e = f.s.db.Exec("UPDATE federation_requests SET status='effect_confirmed' WHERE id=? AND status='reconciliation_required'", id)
	return e
}

// ApprovalDetails показывает владельцу параметры именно той версии, которую он подтверждает.
func (f *Federation) ApprovalDetails(id, digest string) (Request, error) {
	j, q, e := f.job(id)
	if e != nil || j.Status != "awaiting_confirmation" || j.Digest != digest {
		return Request{}, ErrFederation
	}
	rule, e := f.authorize(j.Peer, j.Direction, q)
	if e != nil || rule.Revision != j.Revision {
		return Request{}, ErrFederation
	}
	return q, nil
}

// FederationTrace показывает продвижение очереди без расшифровки запроса.
func (s *Store) FederationTrace(id string) (string, bool) {
	var status string
	var failures int
	err := s.db.QueryRow("SELECT status,COALESCE(failures,0) FROM federation_requests LEFT JOIN federation_retries USING(id) WHERE id=?", id).Scan(&status, &failures)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%s/%d", status, failures), true
}
