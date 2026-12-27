package api

import (
	"context"
	"errors"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type freshFederation struct {
	Ticket, Code string
	Until        time.Time
}

func (s *Server) federationAction(req actionRequest) (dest string, err error) {
	f := s.eng.Federation()
	if req.Action == "set_federation" {
		err = s.eng.Store().SaveSetting(engine.FederationEnabled, req.Params["federation"])
		if !f.Enabled() {
			f.Stop()
		}
		return stayOnAgents(req, agentsScreen), err
	}
	if !strings.HasPrefix(req.Action, "fed1_") {
		return "", errUnhandled
	}
	defer func() {
		if err != nil {
			f.AuditRefusal()
		}
	}()
	if !f.Enabled() {
		return "", store.ErrFederation
	}
	ctx := req.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p := func(k string) string { return strings.TrimSpace(req.Params[k]) }
	num := func(k string) int {
		n, e := strconv.Atoi(p(k))
		if e != nil {
			return -1
		}
		return n
	}
	group, peer, agent := p("group"), p("peer"), p("agent")
	target, extra, _ := strings.Cut(req.Target, "/")
	dest = fedAddr("1")
	if strings.HasPrefix(req.Screen, fedAddr("")) {
		dest = req.Screen
	}
	switch req.Action {
	case "fed1_newgroup":
		_, err = f.NewGroup(p("title"))
	case "fed1_invite":
		ttl := time.Duration(min(60, s.eng.InviteMinutes())) * time.Minute
		var code string
		code, err = f.Invite(agent, group, ttl)
		if err == nil {
			ticket := uuid.NewString()
			s.mu.Lock()
			s.fedInvite = &freshFederation{ticket, code, time.Now().Add(ttl)}
			s.mu.Unlock()
			dest = fedAddr("3-" + ticket)
		}
	case "fed1_join":
		_, err = f.Join(ctx, agent, p("code"))
		dest = fedAddr("2")
	case "fed1_confirm":
		err = f.Confirm(ctx, target, extra)
	case "fed1_withdraw":
		err = f.RevokeInvite(target)
	case "fed1_revoke":
		err = f.Revoke(target)
	case "fed1_rotate":
		err = f.Rotate()
	case "fed1_member":
		err = f.SetMember(group, peer, map[string]string{"Участник": "member", "Чтение": "reader", "Приостановлен": "paused"}[p("role")])
	case "fed1_leader":
		err = f.Leader(group, peer)
	case "fed1_profile":
		err = f.SetProfile(store.FedProfile{Group: group, Peer: peer, Specialty: p("specialty"), Preference: num("preference")})
	case "fed1_rule":
		seconds := num("ttl")
		if seconds < 1 || seconds > 31536000 {
			return "", store.ErrFederation
		}
		var cap store.Capability
		for _, c := range f.Catalog() {
			if c.Name == p("operation") {
				cap = c
				break
			}
		}
		if cap.Name == "" {
			return "", store.ErrFederation
		}
		_, err = f.Grant(store.FedRule{Group: group, Peer: peer, Direction: map[string]string{"Входящие": "in", "Исходящие": "out"}[p("direction")], User: p("user"), Purpose: p("purpose"), Class: "project", Operation: cap.Name, Version: cap.Version, Fields: cap.Fields, Resource: p("resource"), Model: p("model"), Mode: map[string]string{"Запретить": "deny", "Спрашивать": "ask", "Разрешить": "allow"}[p("mode")], Until: time.Now().Unix() + int64(seconds), Remaining: num("calls"), Balance: num("budget"), Bytes: num("bytes")})
	case "fed1_drop":
		err = f.DropGrant(target)
	case "fed1_subscribe":
		for _, r := range f.Rules() {
			if r.ID == target {
				return dest, f.Subscribe(target, r.Until)
			}
		}
		err = store.ErrFederation
	case "fed1_unsubscribe":
		err = f.Unsubscribe(target)
	case "fed1_resolve":
		err = f.ResolveCopy(target, extra == "accept")
	case "fed1_approve", "fed1_reject":
		err = f.Approve(target, extra, req.Action == "fed1_approve")
	case "fed1_cancel":
		err = f.Cancel(target)
	case "fed1_reconcile":
		err = f.Reconcile(target)
	case "fed1_ping":
		err = f.Ping(ctx, target)
	case "fed1_limit":
		err = f.SetLimit(target, num("value"))
	case "fed1_send", "fed1_plan":
		var branches []store.FedBranch
		for _, rid := range strings.Split(p("rule"), ",") {
			var rule store.FedRule
			for _, r := range f.Rules() {
				if r.ID == strings.TrimSpace(rid) && r.Direction == "out" && r.Mode != "deny" {
					rule = r
					break
				}
			}
			if rule.ID == "" {
				return "", store.ErrFederation
			}
			group = rule.Group
			var c store.Capability
			for _, v := range f.Catalog() {
				if v.Name == rule.Operation {
					c = v
					break
				}
			}
			if c.Name == "" || c.Version != rule.Version {
				return "", store.ErrFederation
			}
			q := store.Request{Group: group, Operation: rule.Operation, Version: rule.Version, User: rule.User, Purpose: rule.Purpose, Resource: rule.Resource, Record: p("record"), Query: p("query"), Fields: rule.Fields, Class: rule.Class, Model: rule.Model, Cost: c.Cost, Deadline: min(rule.Until, time.Now().Unix()+int64(f.Limit("retention")))}
			if c.Effect == "import" {
				me, e := f.Identity()
				if e != nil {
					return "", e
				}
				q.Change = &store.Change{Origin: me.ID, Owner: me.ID, Record: q.Record, Value: q.Query, Version: int64(num("version")), Base: int64(num("base")), Confidence: num("confidence"), ChangedAt: time.Now().Unix(), Expires: q.Deadline, Tombstone: p("tombstone") == "true"}
				q.Query = ""
			}
			chosen := rule.Peer
			if req.Action == "fed1_plan" && p("auto") == "true" {
				chosen = ""
			}
			branches = append(branches, store.FedBranch{Peer: chosen, Task: q})
		}
		if req.Action == "fed1_send" {
			if len(branches) != 1 {
				return "", store.ErrFederation
			}
			_, err = f.Submit(ctx, branches[0].Peer, branches[0].Task)
		} else {
			var results []store.FedOutcome
			results, err = f.Plan(ctx, group, branches, num("budget"))
			for _, r := range results {
				if r.Status == "rejected" {
					err = errors.New("часть ветвей отклонена, проверьте список поручений")
					break
				}
			}
		}
	default:
		return "", store.ErrFVersion
	}
	return dest, err
}

// federationRefusal даёт обоим клиентам один ответ при отказе в доступе.
func federationRefusal(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, store.ErrFederation) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Sema-Federation", "denied")
	http.Error(w, store.ErrFederation.Error(), http.StatusForbidden)
	return true
}
