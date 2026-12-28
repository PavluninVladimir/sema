package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
	"slices"
	"time"
)

// В журнале и разрешениях нет текста. Поколение меняется при выходе,
// приостановке и переподключении, даже если идентификатор узла тот же.
const shareSchema = `
CREATE TABLE work_members(grp TEXT,peer TEXT,epoch TEXT DEFAULT(lower(hex(randomblob(16)))),PRIMARY KEY(grp,peer));
INSERT INTO work_members(grp,peer) SELECT grp,peer FROM federation_memberships;
CREATE TRIGGER work_join AFTER INSERT ON federation_memberships BEGIN
 INSERT OR REPLACE INTO work_members(grp,peer) VALUES(new.grp,new.peer);
END;
CREATE TRIGGER work_leave AFTER DELETE ON federation_memberships BEGIN
 DELETE FROM work_members WHERE grp=old.grp AND peer=old.peer;
END;
CREATE TRIGGER work_pause AFTER UPDATE OF role ON federation_memberships WHEN new.role='paused' BEGIN
 UPDATE work_members SET epoch=lower(hex(randomblob(16))) WHERE grp=new.grp AND peer=new.peer;
END;
CREATE TRIGGER work_disconnect AFTER UPDATE OF revoked,local_ok,remote_ok,token ON federation_nodes WHEN new.revoked OR NOT new.local_ok OR NOT new.remote_ok OR old.token<>new.token BEGIN
 UPDATE work_members SET epoch=lower(hex(randomblob(16))) WHERE peer=new.id;
END;
CREATE TABLE work_grants(id TEXT PRIMARY KEY,grp TEXT,peer TEXT,epoch TEXT,kind TEXT,object TEXT,version INTEGER,a INTEGER,b INTEGER,until_at INTEGER,revoked INTEGER DEFAULT 0,batch TEXT,UNIQUE(batch,peer,kind,object,a,b));
CREATE INDEX work_recipient ON work_grants(peer,revoked);
CREATE TABLE work_audit(stamp INTEGER DEFAULT(unixepoch()),grant_id TEXT,peer TEXT,event TEXT);
CREATE TRIGGER work_issue AFTER INSERT ON work_grants BEGIN
 INSERT INTO work_audit(grant_id,peer,event) VALUES(new.id,new.peer,'grant');
END;
CREATE TRIGGER work_withdraw AFTER UPDATE OF revoked ON work_grants WHEN new.revoked BEGIN
 INSERT INTO work_audit(grant_id,peer,event) VALUES(new.id,new.peer,'revoke');
END;
CREATE TABLE work_accounts(account TEXT PRIMARY KEY,epoch TEXT DEFAULT(lower(hex(randomblob(16)))));
INSERT INTO work_accounts(account) SELECT account FROM workspace_members;
CREATE TRIGGER work_account_join AFTER INSERT ON workspace_members BEGIN
 INSERT OR REPLACE INTO work_accounts(account) VALUES(new.account);
END;
CREATE TRIGGER work_account_leave AFTER DELETE ON workspace_members BEGIN
 DELETE FROM work_accounts WHERE account=old.account;
END;
CREATE TRIGGER work_account_change AFTER UPDATE OF token_id,role,expires ON workspace_members BEGIN
 UPDATE work_accounts SET epoch=lower(hex(randomblob(16))) WHERE account=new.account;
END;
CREATE VIEW work_active AS SELECT m.grp,m.peer,w.epoch,n.agent FROM federation_memberships m JOIN work_members w USING(grp,peer) JOIN federation_nodes n ON n.id=m.peer JOIN federation_groups g ON g.id=m.grp WHERE n.local_ok AND n.remote_ok AND NOT n.revoked AND m.role IN ('reader','member')
UNION ALL
SELECT w.id,'account:'||m.account,a.epoch,m.account FROM workspace w CROSS JOIN workspace_members m JOIN work_accounts a USING(account) JOIN api_tokens t ON t.id=m.token_id
 WHERE t.revoked='' AND t.scopes='workspace' AND m.role IN ('admin','member','reviewer','external')
 AND (m.expires='' OR julianday(m.expires)>julianday('now'))
 AND NOT EXISTS(SELECT 1 FROM json_each(w.blocked) WHERE value IN ('view','share'));
`

type WorkMaterial struct {
	Kind, ID   string
	Start, End int
}
type WorkOffer struct {
	RequestID string
	Group     string
	Peers     []string
	All       bool
	Until     int64
	Materials []WorkMaterial
}
type WorkView struct {
	Kind   string
	Title  string `json:",omitempty"`
	Due    string `json:",omitempty"`
	Status string `json:",omitempty"`
	Body   string `json:",omitempty"`
}
type WorkMember struct{ Group, Peer, Agent, Epoch string }
type WorkGrant struct {
	ID             string
	Member         WorkMember
	Material       WorkMaterial
	Version, Until int64
	View           WorkView
	State          string
}

var ErrWorkAccess = errors.New("Доступ недействителен. Сверьте участников, срок и текущую версию материала.")

func (s *Store) WorkMembers() ([]WorkMember, error) {
	rows, e := s.db.Query("SELECT grp,peer,agent,epoch FROM work_active ORDER BY grp,peer")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []WorkMember
	for rows.Next() {
		var m WorkMember
		if e = rows.Scan(&m.Group, &m.Peer, &m.Agent, &m.Epoch); e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func projection(tx *sql.Tx, m WorkMaterial) (v WorkView, version int64, e error) {
	v.Kind = m.Kind
	if m.Kind != "fragment" && (m.Start != 0 || m.End != 0) {
		return v, 0, ErrWorkAccess
	}
	switch m.Kind {
	case "task", "date":
		var done, started bool
		e = tx.QueryRow("SELECT title,due,done,started,version FROM personal_tasks WHERE id=?", m.ID).Scan(&v.Title, &v.Due, &done, &started, &version)
		if m.Kind == "task" {
			v.Status = "К выполнению"
			if started {
				v.Status = "В работе"
			}
			if done {
				v.Status = "Готово"
			}
		} else if v.Due == "" {
			e = ErrWorkAccess
		}
	case "page", "fragment":
		e = tx.QueryRow("SELECT title,body,version FROM wiki_pages WHERE id=?", m.ID).Scan(&v.Title, &v.Body, &version)
		if m.Kind == "fragment" {
			r := []rune(v.Body)
			if m.Start < 0 || m.Start >= m.End || m.End > len(r) {
				return WorkView{}, 0, ErrWorkAccess
			}
			v.Title = ""
			v.Body = string(r[m.Start:m.End])
		}
	default:
		e = ErrWorkAccess
	}
	return
}
func (s *Store) PreviewWork(o WorkOffer) (out []WorkGrant, digest string, e error) {
	e = s.workTx(func(tx *sql.Tx) error { var err error; out, digest, err = previewWork(tx, o); return err })
	return
}
func previewWork(tx *sql.Tx, o WorkOffer) ([]WorkGrant, string, error) {
	if o.Group == "" || o.Until <= time.Now().Unix() || len(o.Materials) == 0 || o.All && len(o.Peers) > 0 {
		return nil, "", ErrWorkAccess
	}
	rows, e := tx.Query("SELECT grp,peer,agent,epoch FROM work_active WHERE grp=? ORDER BY peer", o.Group)
	if e != nil {
		return nil, "", e
	}
	defer rows.Close()
	var members []WorkMember
	for rows.Next() {
		var m WorkMember
		if e = rows.Scan(&m.Group, &m.Peer, &m.Agent, &m.Epoch); e != nil {
			return nil, "", e
		}
		if o.All || slices.Contains(o.Peers, m.Peer) {
			members = append(members, m)
		}
	}
	if rows.Err() != nil || len(members) == 0 || !o.All && len(members) != len(o.Peers) {
		return nil, "", ErrWorkAccess
	}
	var materials []WorkMaterial
	for _, m := range o.Materials {
		if m.Kind != "project" && m.Kind != "dates" {
			materials = append(materials, m)
			continue
		}
		if m.ID == "" {
			return nil, "", ErrWorkAccess
		}
		q := "SELECT 'task',id FROM personal_tasks WHERE project=?1 UNION ALL SELECT 'page',id FROM wiki_pages WHERE project=?1 ORDER BY 1,2"
		if m.Kind == "dates" {
			q = "SELECT 'date',id FROM personal_tasks WHERE project=? AND due<>'' ORDER BY id"
		}
		r, e := tx.Query(q, m.ID)
		if e != nil {
			return nil, "", e
		}
		for r.Next() {
			var item WorkMaterial
			if e = r.Scan(&item.Kind, &item.ID); e != nil {
				r.Close()
				return nil, "", e
			}
			materials = append(materials, item)
		}
		if e = r.Err(); e != nil {
			return nil, "", e
		}
		r.Close()
	}
	var out []WorkGrant
	seen := map[WorkMaterial]bool{}
	for _, m := range materials {
		if seen[m] {
			continue
		}
		seen[m] = true
		v, version, e := projection(tx, m)
		if e != nil {
			return nil, "", ErrWorkAccess
		}
		for _, member := range members {
			out = append(out, WorkGrant{Member: member, Material: m, Version: version, Until: o.Until, View: v})
		}
	}
	if len(out) == 0 {
		return nil, "", ErrWorkAccess
	}
	return out, hash([]byte(encode(o) + encode(out))), nil
}
func (s *Store) ConfirmWork(o WorkOffer, digest string, confirmAll bool) error {
	if o.All && !confirmAll || s.ProfileMode() != ProfileNormal {
		return ErrWorkAccess
	}
	return s.workTx(func(tx *sql.Tx) error {
		grants, current, e := previewWork(tx, o)
		if e != nil || current != digest {
			return ErrWorkAccess
		}
		for _, g := range grants {
			m := g.Material
			if _, e = tx.Exec("INSERT INTO work_grants(id,grp,peer,epoch,kind,object,version,a,b,until_at,batch) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING", rand.Text(), o.Group, g.Member.Peer, g.Member.Epoch, m.Kind, m.ID, g.Version, m.Start, m.End, o.Until, digest); e != nil {
				return e
			}
		}
		return nil
	})
}
func workGrants(tx *sql.Tx, peer string) ([]WorkGrant, error) {
	rows, e := tx.Query(`SELECT g.id,g.grp,g.peer,g.epoch,g.kind,g.object,g.version,g.a,g.b,g.until_at,g.revoked,coalesce(m.agent,''),m.epoch IS NOT NULL FROM work_grants g LEFT JOIN work_active m USING(grp,peer,epoch) WHERE ?='' OR g.peer=? ORDER BY g.rowid`, peer, peer)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []WorkGrant
	for rows.Next() {
		var g WorkGrant
		var revoked, active bool
		if e = rows.Scan(&g.ID, &g.Member.Group, &g.Member.Peer, &g.Member.Epoch, &g.Material.Kind, &g.Material.ID, &g.Version, &g.Material.Start, &g.Material.End, &g.Until, &revoked, &g.Member.Agent, &active); e != nil {
			return nil, e
		}
		switch {
		case revoked:
			g.State = "revoked"
		case !active:
			g.State = "denied"
		case g.Until <= time.Now().Unix():
			g.State = "expired"
		default:
			g.State = "active"
		}
		out = append(out, g)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	for i, g := range out {
		if g.State == "expired" {
			if _, e = tx.Exec("INSERT INTO work_audit(grant_id,peer,event) SELECT ?,?,'expired' WHERE NOT EXISTS(SELECT 1 FROM work_audit WHERE grant_id=? AND event='expired')", g.ID, g.Member.Peer, g.ID); e != nil {
				return nil, e
			}
		}
		if g.State != "active" {
			continue
		}
		v, version, e := projection(tx, g.Material)
		if e != nil || version != g.Version {
			out[i].State = "changed"
			continue
		}
		out[i].View = v
	}
	return out, nil
}
func (s *Store) WorkGrants() (out []WorkGrant, e error) {
	e = s.workTx(func(tx *sql.Tx) error { var err error; out, err = workGrants(tx, ""); return err })
	return
}
func (s *Store) RevokeWork(id string) (remains bool, e error) {
	e = s.workTx(func(tx *sql.Tx) error {
		var peer string
		if err := tx.QueryRow("SELECT peer FROM work_grants WHERE id=?", id).Scan(&peer); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE work_grants SET revoked=1 WHERE id=? AND revoked=0", id); err != nil {
			return err
		}
		list, err := workGrants(tx, peer)
		if err != nil {
			return err
		}
		var target WorkMaterial
		for _, g := range list {
			if g.ID == id {
				target = g.Material
			}
		}
		for _, g := range list {
			if g.State == "active" && g.Material == target {
				remains = true
			}
		}
		return nil
	})
	return
}

// Только аутентифицированный отправитель пакета определяет получателя.
// Ответ не проходит через очередь поручений, индекс, память или кэш.
func (s *Store) readWork(peer string, datesOnly bool) ([]WorkView, error) {
	if peer == "" || s.ProfileMode() != ProfileNormal {
		return nil, ErrWorkAccess
	}
	return s.readWorkAs(peer, datesOnly, nil, "")
}

func (s *Store) WorkspaceWork(token *APIToken, space string, datesOnly bool) ([]WorkView, error) {
	if token == nil || space == "" || s.ProfileMode() != ProfileNormal {
		return nil, ErrWorkAccess
	}
	return s.readWorkAs("", datesOnly, token, space)
}
func (s *Store) readWorkAs(peer string, datesOnly bool, token *APIToken, space string) ([]WorkView, error) {
	out := []WorkView{}
	e := s.workTx(func(tx *sql.Tx) error {
		if token != nil {
			member, blocked, err := membership(tx, token, space)
			if err != nil || slices.Contains(blocked, workspace.View) {
				return ErrWorkAccess
			}
			peer = "account:" + member.Account
		}
		list, e := workGrants(tx, peer)
		if e != nil {
			return e
		}
		seen := map[WorkMaterial]bool{}
		for _, g := range list {
			if token != nil && g.Member.Group != space {
				continue
			}
			if datesOnly && g.Material.Kind != "date" {
				continue
			}
			event := "denied"
			if g.State == "active" && g.Until > time.Now().Unix() {
				event = "read"
				if !seen[g.Material] {
					seen[g.Material] = true
					out = append(out, g.View)
				}
			}
			if _, e = tx.Exec("INSERT INTO work_audit(grant_id,peer,event) VALUES(?,?,?)", g.ID, peer, event); e != nil {
				return e
			}
		}
		if len(list) == 0 {
			_, e = tx.Exec("INSERT INTO work_audit(grant_id,peer,event) VALUES('',?,'denied')", peer)
		}
		return e
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}
func (f *Federation) SharedWork(ctx context.Context, source string) ([]WorkView, error) {
	return f.sharedViews(ctx, source, "work.read")
}
func (f *Federation) SharedDates(ctx context.Context, source string) ([]WorkView, error) {
	return f.sharedViews(ctx, source, "work.dates")
}
func (f *Federation) sharedViews(ctx context.Context, source, op string) ([]WorkView, error) {
	p, e := f.peer(source)
	if e != nil || !p.Active() || f.s.ProfileMode() != ProfileNormal {
		return nil, ErrWorkAccess
	}
	reply, e := f.exchange(ctx, p, FedMessage{Operation: op})
	if e != nil {
		return nil, e
	}
	var out []WorkView
	current, e := f.peer(source)
	if e != nil || !current.Active() || current.Token != p.Token || json.Unmarshal([]byte(reply.Result), &out) != nil {
		return nil, ErrWorkAccess
	}
	return out, nil
}

// Журнал владельца. Тексты и названия материалов не записываются.
type WorkAuditEvent struct {
	Stamp              int64
	Grant, Peer, Event string
}

func (s *Store) WorkAudit() ([]WorkAuditEvent, error) {
	rows, e := s.db.Query("SELECT stamp,grant_id,peer,event FROM work_audit ORDER BY rowid DESC LIMIT 200")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var events []WorkAuditEvent
	for rows.Next() {
		var event WorkAuditEvent
		if e = rows.Scan(&event.Stamp, &event.Grant, &event.Peer, &event.Event); e != nil {
			return nil, e
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
