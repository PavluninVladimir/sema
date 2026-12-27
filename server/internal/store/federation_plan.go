package store

import (
	"cmp"
	"context"
	"fmt"
	"github.com/google/uuid"
	"slices"
	"strings"
	"time"
)

type FedProfile struct {
	Peer, Group, Specialty string
	Preference             int
}
type FedCandidate struct {
	Peer, Why string
	Score     int
}
type FedBranch struct {
	Peer string
	Task Request
}
type FedOutcome struct {
	Peer, ID, Reason, Status string
	Reply                    Reply
}

func (f *Federation) SetProfile(p FedProfile) error {
	if p.Preference < 0 || p.Preference > 100 || p.Specialty != "" && !fedName.MatchString(p.Specialty) {
		return ErrFederation
	}
	if !changed(f.s.db.Exec("INSERT OR REPLACE INTO federation_profiles SELECT grp,peer,?,? FROM federation_memberships WHERE grp=? AND peer=? AND role!='paused'", p.Specialty, p.Preference, p.Group, p.Peer)) {
		return ErrFederation
	}
	return nil
}
func (f *Federation) Candidates(q Request) []FedCandidate {
	self, e := f.Identity()
	if e != nil {
		return nil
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
	peers, _ := f.Peers()
	var out []FedCandidate
	for _, p := range peers {
		if !p.Active() || f.Online == nil || !f.Online(p.Agent) {
			continue
		}
		r, e := f.authorize(p.ID, "out", q)
		if e != nil {
			continue
		}
		var remaining, balance int
		if f.s.db.QueryRow("SELECT remaining,balance FROM federation_grants WHERE id=?", r.ID).Scan(&remaining, &balance) != nil || remaining == 0 || balance < q.Cost {
			continue
		}
		var specialty string
		var pref, load, good, bad int
		_ = f.s.db.QueryRow("SELECT specialty,preference FROM federation_profiles WHERE grp=? AND peer=?", q.Group, p.ID).Scan(&specialty, &pref)
		_ = f.s.db.QueryRow(`SELECT COALESCE(SUM(status IN ('running','waiting','queued')),0),COALESCE(SUM(status='completed'),0),COALESCE(SUM(status='failed'),0)
 FROM federation_requests WHERE grp=? AND peer=? AND operation=? AND direction='out'`, q.Group, p.ID, q.Operation).Scan(&load, &good, &bad)
		affinity := 0
		if specialty == q.Operation {
			affinity = 25
		}
		score := pref + affinity + 20*good/(1+good+bad) - load*5 - q.Cost
		out = append(out, FedCandidate{p.ID, fmt.Sprintf("профиль +%d, предпочтение %d, стоимость %d, в работе %d, успешных %d из %d", affinity, pref, q.Cost, load, good, good+bad), score})
	}
	slices.SortFunc(out, func(a, b FedCandidate) int {
		if a.Score != b.Score {
			return cmp.Compare(b.Score, a.Score)
		}
		return strings.Compare(a.Peer, b.Peer)
	})
	return out
}
func (f *Federation) Plan(ctx context.Context, group string, branches []FedBranch, budget int) ([]FedOutcome, error) {
	self, e := f.Identity()
	if e != nil {
		return nil, e
	}
	var leader string
	if f.s.db.QueryRow("SELECT leader FROM federation_groups WHERE id=?", group).Scan(&leader) != nil || leader != self.ID || budget < 0 || budget > f.Limit("budget") || len(branches) == 0 || len(branches) > f.Limit("branches") {
		return nil, ErrFederation
	}
	total := 0
	for _, b := range branches {
		if b.Task.Group != group || len(b.Task.Path) != 0 || b.Task.Cost < 0 || b.Task.Cost > budget-total {
			return nil, ErrFederation
		}
		total += b.Task.Cost
	}
	corr := uuid.NewString()
	var out []FedOutcome
	for _, b := range branches {
		q := b.Task
		q.ID = uuid.NewString()
		q.Correlation = corr
		q.Path = []string{self.ID}
		item := FedOutcome{ID: q.ID, Status: "rejected", Peer: b.Peer, Reason: "нет разрешённого маршрута"}
		for _, c := range f.Candidates(q) {
			if b.Peer != "" && b.Peer != c.Peer {
				continue
			}
			// Check remote permission and model availability without sending the payload.
			probe := q
			probe.Query, probe.Record = "", ""
			if q.Change != nil {
				v := *q.Change
				v.Value = ""
				v.Record = "probe"
				probe.Change = &v
			}
			p, err := f.peer(c.Peer)
			if err != nil {
				continue
			}
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			info, err := f.exchange(check, p, FedMessage{Operation: "capabilities.list", Request: probe})
			cancel()
			if err != nil || info.Status != "catalog" || len(info.Catalog) != 1 || info.Catalog[0].Name != q.Operation || info.Catalog[0].Version != q.Version {
				continue
			}
			item.Peer = c.Peer
			r, err := f.Submit(ctx, c.Peer, q)
			if err == nil {
				item.Reason = c.Why
				item.Status = r.Status
				item.Reply = r
			}
			break
		}
		out = append(out, item)
	}
	return out, nil
}
func (f *Federation) Collect(ids []string) []FedOutcome {
	var out []FedOutcome
	for _, id := range ids {
		item := FedOutcome{ID: id, Status: "unavailable"}
		if r, e := f.Result(id); e == nil {
			item.Reply = r
			item.Status = r.Status
		}
		out = append(out, item)
	}
	return out
}

type FedView struct {
	Groups                  []FedGroup
	Codes                   []FedCode
	Peers                   []FedPeer
	Members                 []FedMember
	Rules                   []FedRule
	Jobs                    []FedJob
	History                 []FedAudit
	Copies                  []FedCopy
	Limits                  map[string]int
	Pending, Failures, Cost int
}

func (f *Federation) View() FedView {
	var v FedView
	if !f.Enabled() {
		return v
	}
	v.Peers, _ = f.Peers()
	v.Rules = f.Rules()
	v.Copies = f.Copies()
	v.Limits = map[string]int{}
	now := time.Now().Unix()
	_, _ = f.s.db.Exec("UPDATE federation_requests SET body='',result='',status=CASE WHEN operation=? AND status IN ('rejected','cancelled') THEN status ELSE 'expired' END WHERE deadline<=? AND status NOT IN ('expired','reconciliation_required','effect_confirmed','running') AND NOT (operation=? AND status IN ('rejected','cancelled') AND body='' AND result='')", AgendaReserve, now, AgendaReserve)
	_, _ = f.s.db.Exec("DELETE FROM federation_audit WHERE stamp<?", now-int64(f.Limit("retention")))
	rows, e := f.s.db.Query("SELECT id,title,leader FROM federation_groups ORDER BY title")
	if e == nil {
		for rows.Next() {
			var g FedGroup
			if rows.Scan(&g.ID, &g.Title, &g.Leader) == nil {
				v.Groups = append(v.Groups, g)
			}
		}
		rows.Close()
	}
	rows, e = f.s.db.Query("SELECT digest,agent,grp,until_at FROM federation_invitations WHERE revoked=0 AND claimed='' AND until_at>?", now)
	if e == nil {
		for rows.Next() {
			var c FedCode
			if rows.Scan(&c.ID, &c.Agent, &c.Group, &c.Expires) == nil {
				v.Codes = append(v.Codes, c)
			}
		}
		rows.Close()
	}
	rows, e = f.s.db.Query("SELECT grp,peer,role FROM federation_memberships")
	if e == nil {
		for rows.Next() {
			var m FedMember
			if rows.Scan(&m.Group, &m.Peer, &m.Role) == nil {
				v.Members = append(v.Members, m)
			}
		}
		rows.Close()
	}
	rows, e = f.s.db.Query("SELECT " + jobColumns + " FROM federation_requests ORDER BY stamp DESC LIMIT 100")
	if e == nil {
		for rows.Next() {
			var j FedJob
			if j.scan(rows) == nil {
				v.Jobs = append(v.Jobs, j)
			}
		}
		rows.Close()
	}
	rows, e = f.s.db.Query("SELECT stamp,peer,grp,corr,operation,status,cost,bytes,delay FROM federation_audit ORDER BY id DESC LIMIT 100")
	if e == nil {
		for rows.Next() {
			var a FedAudit
			if rows.Scan(&a.At, &a.Peer, &a.Group, &a.Correlation, &a.Operation, &a.Status, &a.Cost, &a.Bytes, &a.Delay) == nil {
				v.History = append(v.History, a)
			}
		}
		rows.Close()
	}
	rows, e = f.s.db.Query("SELECT name,value FROM federation_limits")
	if e == nil {
		for rows.Next() {
			var k string
			var n int
			if rows.Scan(&k, &n) == nil {
				v.Limits[k] = n
			}
		}
		rows.Close()
	}
	_ = f.s.db.QueryRow("SELECT COUNT(*) FROM federation_requests WHERE status IN ('queued','waiting','running','awaiting_confirmation')").Scan(&v.Pending)
	_ = f.s.db.QueryRow("SELECT COUNT(*) FROM federation_audit WHERE status IN ('denied','failed')").Scan(&v.Failures)
	_ = f.s.db.QueryRow("SELECT COALESCE(SUM(cost),0) FROM federation_audit").Scan(&v.Cost)
	return v
}
