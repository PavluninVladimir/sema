package store

import (
	"database/sql"
	"encoding/json"

	"github.com/google/uuid"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Capability struct {
	Name, Version, Schema, Effect, Class, Method string
	Fields                                       []string
	Cost, Limit                                  int
	Confirm                                      bool
}
type Request struct {
	Interval                                                                                         *BusyInterval `json:",omitempty"`
	ID, Correlation, Group, Operation, Version, Resource, User, Purpose, Class, Model, Query, Record string
	Deadline                                                                                         int64
	Cost                                                                                             int
	Fields, Path                                                                                     []string
	Change                                                                                           *Change
}
type Projection struct {
	ID    string `json:",omitempty"`
	Title string `json:",omitempty"`
	Text  string `json:",omitempty"`
	Count *int   `json:",omitempty"`
}
type FedRule struct {
	ID, Group, Peer, Direction, Operation, Version, Resource, Mode, Revision string
	User, Purpose, Class, Model                                              string
	Fields                                                                   []string
	Until                                                                    int64
	Remaining, Balance, Bytes                                                int
}
type FedMember struct{ Group, Peer, Role string }
type FedGroup struct{ ID, Title, Leader string }
type FedCode struct {
	ID, Agent, Group string
	Expires          int64
}

var fedName = regexp.MustCompile(`^[a-zA-Z0-9._:/-]{1,128}$`)

func (f *Federation) Catalog() []Capability {
	list := []Capability{{Name: AgendaReserve, Version: "1", Schema: "calendar/interval", Effect: "write", Class: "project", Method: "agent-link", Fields: []string{"status"}, Limit: 1}}
	for op, fields := range map[string]string{
		"tasks.count": "count", "tasks.get": "title", "tasks.search": "title",
		"memory.get": "text", "memory.search": "text", "model.count": "count", "tasks.create": "title",
		"sync.memory": "text", "sync.task": "title", "sync.skill": "text", "sync.setting": "text", "sync.result": "text", "event.notice": "text",
	} {
		effect := "read"
		if strings.HasPrefix(op, "sync.") || op == "event.notice" {
			effect = "import"
		}
		if op == "tasks.create" {
			effect = "write"
		}
		c := Capability{Name: op, Version: "1", Schema: "project/record", Effect: effect, Class: "project", Method: "agent-link", Fields: []string{fields}, Limit: 50, Confirm: effect == "write"}
		if op == "model.count" {
			c.Cost = 1
			c.Schema = "local/count"
		}
		list = append(list, c)
	}
	if f.Extra != nil {
		for _, c := range f.Extra() {
			if fedName.MatchString(c.Name) && c.Method == "describe" && c.Version != "" {
				list = append(list, c)
			}
		}
	}
	slices.SortFunc(list, func(a, b Capability) int { return strings.Compare(a.Name, b.Name) })
	return list
}
func (f *Federation) capability(name string) (Capability, bool) {
	for _, c := range f.Catalog() {
		if c.Name == name {
			return c, true
		}
	}
	return Capability{}, false
}
func (f *Federation) Peers() ([]FedPeer, error) {
	rows, err := f.s.db.Query("SELECT id FROM federation_nodes ORDER BY id")
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []FedPeer
	for _, id := range ids {
		p, e := f.peer(id)
		if e != nil {
			return nil, e
		}
		p.Token = ""
		out = append(out, p)
	}
	return out, rows.Err()
}
func (f *Federation) SetMember(group, id, role string) error {
	p, e := f.peer(id)
	if !f.Enabled() || e != nil || !p.Active() || !slices.Contains([]string{"member", "reader", "paused"}, role) {
		return ErrFederation
	}
	tx, e := f.s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if !changed(tx.Exec("INSERT INTO federation_memberships SELECT id,?,? FROM federation_groups WHERE id=? ON CONFLICT(grp,peer) DO UPDATE SET role=excluded.role", id, role, group)) {
		return ErrFederation
	}
	if role == "paused" {
		for _, q := range []string{"UPDATE federation_groups SET leader='' WHERE id=? AND leader=?", "DELETE FROM federation_grants WHERE grp=? AND peer=?", "DELETE FROM federation_versions WHERE grp=? AND peer=?", "DELETE FROM federation_subscriptions WHERE grp=? AND peer=?"} {
			if _, e = tx.Exec(q, group, id); e != nil {
				return e
			}
		}
	}
	e = tx.Commit()
	f.stop(id)
	return e
}
func (f *Federation) Leader(group, id string) error {
	own, e := f.Identity()
	if e != nil {
		return e
	}
	if !changed(f.s.db.Exec("UPDATE federation_groups SET leader=? WHERE id=? AND (?='' OR ?=? OR EXISTS(SELECT 1 FROM federation_memberships m JOIN federation_nodes n ON n.id=m.peer WHERE m.grp=? AND m.peer=? AND m.role='member' AND n.local_ok=1 AND n.remote_ok=1 AND n.revoked=0))", id, group, id, id, own.ID, group, id)) {
		return ErrFederation
	}
	return nil
}
func (f *Federation) Grant(r FedRule) (string, error) {
	c, ok := f.capability(r.Operation)
	if !f.Enabled() || !ok || r.Version != c.Version || !validID(r.Group) || !validID(r.Peer) || !slices.Contains([]string{"in", "out"}, r.Direction) || !slices.Contains([]string{"deny", "ask", "allow"}, r.Mode) || r.Resource == "" || len(r.Resource) > 180 || !fedName.MatchString(r.User) || !fedName.MatchString(r.Purpose) || r.Class != "project" || !slices.Equal(c.Fields, r.Fields) || r.Remaining < 1 || r.Balance < 0 || r.Balance > f.Limit("budget") || r.Bytes < 1 || r.Bytes > f.Limit("bytes") || r.Until <= time.Now().Unix() {
		return "", ErrFederation
	}
	if r.Operation == AgendaReserve && (r.Resource != "local" || r.User != "owner" || r.Purpose != "agenda") {
		return "", ErrFederation
	}
	if (r.Operation == "model.count") != (r.Model != "") {
		return "", ErrFederation
	}
	p, err := f.peer(r.Peer)
	if err != nil || !p.Active() {
		return "", ErrFederation
	}
	r.ID = uuid.NewString()
	r.Revision = uuid.NewString()
	tx, err := f.s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var role string
	if tx.QueryRow("SELECT role FROM federation_memberships WHERE peer=? AND grp=?", r.Peer, r.Group).Scan(&role) != nil || role == "paused" {
		return "", ErrFederation
	}
	if _, err = tx.Exec("INSERT INTO federation_grants VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(grp,peer,direction,operation,resource) DO UPDATE SET id=excluded.id,mode=excluded.mode,rule=excluded.rule,revision=excluded.revision,remaining=excluded.remaining,balance=excluded.balance", r.ID, r.Group, r.Peer, r.Direction, r.Operation, r.Resource, r.Mode, encode(r), r.Revision, r.Remaining, r.Balance); err != nil {
		return "", err
	}
	if err = clearFedCache(tx, r); err != nil {
		return "", err
	}
	err = tx.Commit()
	f.stop(r.Peer)
	return r.ID, err
}

type fedExec interface {
	Exec(string, ...any) (sql.Result, error)
}

func clearFedCache(tx fedExec, r FedRule) error {
	if _, e := tx.Exec("DELETE FROM federation_versions WHERE peer=? AND grp=? AND kind=? AND resource=?", r.Peer, r.Group, r.Operation, r.Resource); e != nil {
		return e
	}
	_, e := tx.Exec("DELETE FROM federation_subscriptions WHERE peer=? AND grp=? AND kind=? AND resource=?", r.Peer, r.Group, r.Operation, r.Resource)
	return e
}
func (f *Federation) DropGrant(id string) error {
	tx, e := f.s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var raw string
	var r FedRule
	if tx.QueryRow("SELECT rule FROM federation_grants WHERE id=?", id).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &r) != nil {
		return ErrFederation
	}
	if _, e = tx.Exec("DELETE FROM federation_grants WHERE id=?", id); e != nil {
		return e
	}
	if e = clearFedCache(tx, r); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE federation_requests SET body='',result='',status=CASE WHEN operation=? AND status IN ('rejected','cancelled') THEN status WHEN status='running' THEN 'reconciliation_required' ELSE 'revoked' END WHERE grant_id=?", AgendaReserve, id); e != nil {
		return e
	}
	if e = tx.Commit(); e == nil {
		f.stop(r.Peer)
	}
	return e
}
func (f *Federation) authorize(peer, dir string, q Request) (FedRule, error) {
	var r FedRule
	c, ok := f.capability(q.Operation)
	now := time.Now().Unix()
	if !ok || !f.Enabled() || !validID(q.ID) || !validID(q.Correlation) || !validID(q.Group) || q.Deadline <= now || q.Version != c.Version || q.Cost != c.Cost || q.Class != "project" || len(q.Path) != 1 || !slices.Equal(q.Fields, c.Fields) {
		return r, ErrFederation
	}
	self, e := f.Identity()
	if e != nil {
		return r, e
	}
	if (dir == "in" && q.Path[0] != peer) || (dir == "out" && q.Path[0] != self.ID) {
		return r, ErrFederation
	}
	p, e := f.peer(peer)
	if e != nil || !p.Active() {
		return r, ErrFederation
	}
	cert, e := f.agent(p.Agent)
	if e != nil || cert != p.Cert {
		return r, ErrFederation
	}
	var raw, role string
	e = f.s.db.QueryRow("SELECT g.rule,m.role FROM federation_grants g JOIN federation_memberships m ON m.grp=g.grp AND m.peer=g.peer WHERE g.grp=? AND g.peer=? AND g.direction=? AND g.operation=? AND g.resource=?", q.Group, peer, dir, q.Operation, q.Resource).Scan(&raw, &role)
	if e != nil || json.Unmarshal([]byte(raw), &r) != nil || r.Mode == "deny" || r.Version != q.Version || r.User != q.User || r.Model != q.Model || r.Purpose != q.Purpose || r.Class != q.Class || q.Deadline > r.Until || len(encode(q)) > r.Bytes || !slices.Equal(r.Fields, q.Fields) || role != "member" && !(role == "reader" && c.Effect == "read") {
		return r, ErrFederation
	}
	if !f.allowProfileRequest(dir, q, r) {
		return r, ErrFederation
	}
	if dir == "in" && (q.Operation == "memory.get" || q.Operation == "memory.search") {
		area, ok := f.s.MemoryArea(q.Resource)
		if !ok || !area.Outbound {
			return r, ErrFederation
		}
	}
	if c.Effect == "import" {
		if dir == "in" {
			var ok int
			if q.Change == nil || f.s.db.QueryRow("SELECT 1 FROM federation_subscriptions WHERE peer=? AND grp=? AND kind=? AND resource=? AND fields=? AND expires>=?", peer, q.Group, q.Operation, q.Resource, encode(q.Fields), q.Change.Expires).Scan(&ok) != nil {
				return r, ErrFederation
			}
		}
		if q.Change == nil || q.Change.Owner != q.Path[0] || q.Change.Origin != q.Path[0] || q.Change.Expires > q.Deadline || q.Change.Expires <= now || q.Change.Record == "" || q.Change.Confidence < 0 || q.Change.Confidence > 100 {
			return r, ErrFederation
		}
	} else if q.Change != nil {
		return r, ErrFederation
	}
	if q.Model != "" && dir == "in" && (f.Models == nil || !f.Models(q.Model)) {
		return r, ErrFederation
	}
	if (q.Query != "" || q.Change != nil) && (f.Safe == nil || !f.Safe(q.Query) || q.Change != nil && !f.Safe(q.Change.Value)) {
		return r, ErrFederation
	}
	if c.Confirm && dir == "in" {
		r.Mode = "ask"
	}
	return r, nil
}
func (f *Federation) Visible(peer, group, user, resource string) []Capability {
	var out []Capability
	p, e := f.peer(peer)
	if e != nil || !p.Active() {
		return nil
	}
	cert, e := f.agent(p.Agent)
	if e != nil || cert != p.Cert {
		return nil
	}
	var role string
	if f.s.db.QueryRow("SELECT role FROM federation_memberships WHERE peer=? AND grp=?", peer, group).Scan(&role) != nil {
		return nil
	}
	for _, r := range f.Rules() {
		if mode := f.s.ProfileMode(); mode == ProfileLocal || (mode == ProfileHybrid && r.Operation != AgendaReserve) {
			continue
		}
		if r.Peer != peer || r.Group != group || r.User != user || r.Resource != resource || r.Direction != "in" || r.Mode == "deny" || r.Until <= time.Now().Unix() {
			continue
		}
		if c, ok := f.capability(r.Operation); ok && c.Version == r.Version && (role == "member" || role == "reader" && c.Effect == "read") {
			out = append(out, c)
		}
	}
	return out
}
func (f *Federation) Rules() []FedRule {
	rows, e := f.s.db.Query("SELECT rule,remaining,balance FROM federation_grants ORDER BY grp,peer,operation")
	if e != nil {
		return nil
	}
	defer rows.Close()
	var rules []FedRule
	for rows.Next() {
		var r FedRule
		var raw string
		var n, b int
		if rows.Scan(&raw, &n, &b) == nil && json.Unmarshal([]byte(raw), &r) == nil {
			r.Remaining = n
			r.Balance = b
			rules = append(rules, r)
		}
	}
	return rules
}
