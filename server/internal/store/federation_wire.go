package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"golang.org/x/crypto/nacl/box"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// Strict запрещает повтор полей, включая имена с экранированными символами.
func Strict(raw []byte, dst any, depth int) error {
	if !utf8.Valid(raw) {
		return ErrFederation
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(n int) error {
		if n < 0 {
			return ErrFederation
		}
		t, err := d.Token()
		if err != nil {
			return err
		}
		op, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			if op == '{' {
				k, err := d.Token()
				name, ok := k.(string)
				if err != nil || !ok {
					return ErrFederation
				}
				name = strings.ToLower(name)
				if seen[name] {
					return ErrFederation
				}
				seen[name] = true
			}
			if err := walk(n - 1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if walk(depth) != nil {
		return ErrFederation
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrFederation
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

type Packet struct {
	V               int
	From            FedNode
	To, ID          string
	Issued, Expires int64
	Body, Signature []byte
}
type FedMessage struct {
	Operation, Group, Token string
	Request                 Request
	Reply                   Reply
	Status                  int
	Model                   *modelMessage `json:",omitempty"`
}
type Reply struct {
	ID, Status, Result, Class string
	Items                     []Projection
	Catalog                   []Capability
	Model                     []byte `json:",omitempty"`
}

func (f *Federation) Limit(key string) int {
	var v int
	if f.s.db.QueryRow("SELECT value FROM federation_limits WHERE name=?", key).Scan(&v) != nil || v < 1 {
		return 1
	}
	return v
}
func (f *Federation) SetLimit(k string, n int) error {
	max := map[string]int{"bytes": 262144, "rate": 10000, "depth": 32, "parallel": 64, "attempts": 10, "branches": 16, "budget": 100000000, "seconds": 300, "skew": 60, "retention": 2592000}
	if n < 1 || n > max[k] || !changed(f.s.db.Exec("UPDATE federation_limits SET value=? WHERE name=?", n, k)) {
		return ErrFederation
	}
	return nil
}
func (f *Federation) enter(ctx context.Context, id, attempt string) (context.Context, func(), error) {
	max := f.Limit("parallel")
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, g := range f.live {
		total += len(g)
	}
	if total >= max || f.live[id][attempt] != nil {
		return nil, nil, ErrFederation
	}
	if f.live[id] == nil {
		f.live[id] = map[string]context.CancelFunc{}
	}
	c, cancel := context.WithCancel(ctx)
	f.live[id][attempt] = cancel
	return c, func() {
		cancel()
		f.mu.Lock()
		delete(f.live[id], attempt)
		if len(f.live[id]) == 0 {
			delete(f.live, id)
		}
		f.mu.Unlock()
	}, nil
}
func (f *Federation) pack(to FedNode, id string, m FedMessage) (Packet, error) {
	k, err := f.private()
	if err != nil || !to.valid() {
		return Packet{}, ErrFederation
	}
	b, _ := hex.DecodeString(to.Box)
	raw := []byte(encode(m))
	if len(raw) > f.Limit("bytes") {
		return Packet{}, ErrFederation
	}
	body, err := box.SealAnonymous(nil, raw, (*[32]byte)(b), rand.Reader)
	if err != nil {
		return Packet{}, err
	}
	now := time.Now().Unix()
	p := Packet{V: 1, ID: id, From: k.Node, To: to.Address, Issued: now, Expires: now + int64(f.Limit("seconds")), Body: body}
	p.Signature = ed25519.Sign(k.Sign, []byte(encode(p)))
	return p, nil
}
func (f *Federation) unpack(p Packet) (FedMessage, error) {
	var m FedMessage
	if p.V != 1 {
		return m, ErrFVersion
	}
	now := time.Now().Unix()
	if !p.From.valid() || !validID(p.ID) || len(p.Body) > f.Limit("bytes")+box.AnonymousOverhead || p.Expires <= now || p.Issued > now+int64(f.Limit("skew")) || p.Issued <= 0 || p.Expires <= p.Issued || p.Expires-p.Issued > int64(f.Limit("seconds")) {
		return m, ErrFederation
	}
	sig := p.Signature
	p.Signature = nil
	pub, _ := hex.DecodeString(p.From.Key)
	if !ed25519.Verify(pub, []byte(encode(p)), sig) {
		return m, ErrFederation
	}
	k, err := f.private()
	if err != nil || k.Node.Address != p.To || k.Node.ID == p.From.ID {
		return m, ErrFederation
	}
	b, _ := hex.DecodeString(k.Node.Box)
	raw, ok := box.OpenAnonymous(nil, p.Body, (*[32]byte)(b), &k.Private)
	if !ok || Strict(raw, &m, f.Limit("depth")) != nil {
		return m, ErrFederation
	}
	return m, nil
}
func (f *Federation) reserve(p Packet, profile bool) error {
	now := time.Now().Unix()
	rate := f.Limit("rate")
	if profile {
		// Profile transfers use many bounded frames. Keep them out of the
		// regular federation quota while retaining the shared replay ledger.
		rate = 1536
	}
	tx, err := f.s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM federation_attempts WHERE expires<=? AND stamp<=?", now, now-60); err != nil {
		return err
	}
	if !changed(tx.Exec("INSERT INTO federation_attempts(sender,id,expires,stamp,profile) SELECT ?,?,?,?,? WHERE (SELECT COUNT(*) FROM federation_attempts WHERE profile=? AND stamp>?)<?", p.From.ID, p.ID, p.Expires, now, profile, profile, now-60, rate)) {
		return ErrFConflict
	}
	return tx.Commit()
}
func (f *Federation) exchange(ctx context.Context, p FedPeer, m FedMessage) (Reply, error) {
	cert, err := f.agent(p.Agent)
	if err != nil || cert != p.Cert || f.Relay == nil {
		return Reply{}, ErrFederation
	}
	id := uuid.NewString()
	c := ctx
	if m.Operation != "rpc" {
		c2, leave, err := f.enter(ctx, p.ID, id)
		if err != nil {
			return Reply{}, err
		}
		defer leave()
		c = c2
	}
	packet, err := f.pack(p.FedNode, id, m)
	if err != nil {
		return Reply{}, err
	}

	c, cancel := context.WithDeadline(c, time.Unix(packet.Expires, 0))
	defer cancel()
	if err := c.Err(); err != nil {
		return Reply{}, err
	}
	if m.Operation == "rpc" && m.Request.Operation == AgendaReserve {
		q := m.Request
		r, err := f.authorize(p.ID, "out", q)
		if err != nil {
			return Reply{}, err
		}
		var current int
		err = f.s.db.QueryRowContext(c, "SELECT 1 FROM federation_requests WHERE id=? AND peer=? AND direction='out' AND status='running' AND grant_id=? AND revision=? AND deadline>?", q.ID, p.ID, r.ID, r.Revision, time.Now().Unix()).Scan(&current)
		if err != nil || current != 1 {
			return Reply{}, ErrFederation
		}
	}
	if m.Operation == "model.rpc" && !f.modelBindingActive(p) {
		return Reply{}, ErrFederation
	}
	ans, err := f.Relay(c, p.Agent, packet)
	if err != nil || c.Err() != nil {
		return Reply{}, errors.New("нет ответа от узла")
	}
	if ans.ID != id || ans.From != p.FedNode {
		return Reply{}, ErrFederation
	}
	result, err := f.unpack(ans)
	if err != nil || result.Operation != "reply" || result.Status != 200 {
		return Reply{}, ErrFederation
	}
	return result.Reply, nil
}
func (f *Federation) Receive(ctx context.Context, agent string, p Packet) (Packet, error) {
	cert, err := f.agent(agent)
	if err != nil {
		return Packet{}, err
	}
	m, err := f.unpack(p)
	if err != nil {
		return Packet{}, err
	}
	c, leave, err := f.enter(ctx, p.From.ID, p.ID)
	if err != nil {
		return Packet{}, err
	}
	defer leave()
	profile := m.Operation == "model.rpc" && m.Model != nil && (m.Model.Operation == "profile.ui" || m.Model.Operation == "profile.full")
	if profile {
		peer, err := f.peer(p.From.ID)
		if err != nil || !peer.Active() || peer.FedNode != p.From || peer.Agent != agent || peer.Cert != cert ||
			m.Model.Binding != peer.Token || !f.ProfileAllowed(peer.ID) {
			return Packet{}, ErrFederation
		}
	}
	if err = f.reserve(p, profile); err != nil {
		return Packet{}, err
	}
	var r Reply
	if m.Operation == "pair.claim" {
		err = f.bind(agent, cert, m.Group, p.From, m.Token, true)
		if err == nil && f.Notify != nil {
			f.Notify("Сверьте отпечаток нового узла")
		}
	} else {
		peer, e := f.peer(p.From.ID)
		if e != nil || peer.FedNode != p.From || peer.Revoked || agent != peer.Agent || peer.Cert != cert {
			return Packet{}, ErrFederation
		}
		switch m.Operation {
		case "pair.confirm":
			if !changed(f.s.db.Exec("UPDATE federation_nodes SET remote_ok=1 WHERE id=? AND token=? AND revoked=0", peer.ID, m.Token)) {
				return Packet{}, ErrFederation
			}
		case "model.rpc":
			r, err = f.receiveModel(c, peer, m.Model, p.Expires)
		case "personal.ready", "personal.part":
			r, err = f.receivePersonal(c, peer, m)
		case "work.read", "work.dates":
			if !peer.Active() {
				return Packet{}, ErrFederation
			}
			views, readErr := f.s.readWork(peer.ID, m.Operation == "work.dates")
			if readErr != nil {
				return Packet{}, ErrFederation
			}
			r.Result = encode(views)
		case "ping":
			if !peer.Active() {
				return Packet{}, ErrFederation
			}
			r.Status = "online"
		case "capabilities.list":
			if !peer.Active() {
				return Packet{}, ErrFederation
			}
			q := m.Request
			r.Status = "catalog"
			for _, cap := range f.Visible(peer.ID, q.Group, q.User, q.Resource) {
				if cap.Name != q.Operation || cap.Version != q.Version {
					continue
				}
				if _, e := f.authorize(peer.ID, "in", q); e == nil {
					r.Catalog = []Capability{cap}
				}
			}
		case "status":
			j, _, e := f.job(m.Request.ID)
			if !peer.Active() || e != nil || j.Direction != "in" || j.Peer != peer.ID || j.Digest != m.Token {
				return Packet{}, ErrFederation
			}
			r, err = f.Result(j.ID)
		case "cancel":
			j, _, e := f.job(m.Request.ID)
			if !peer.Active() || e != nil || j.Direction != "in" || j.Peer != peer.ID {
				return Packet{}, ErrFederation
			}
			err = f.Cancel(j.ID)
			if err == nil {
				r, err = f.Result(j.ID)
			}
		case "rpc":
			if !peer.Active() {
				return Packet{}, ErrFederation
			}
			r, err = f.Accept(c, peer.ID, m.Request)
			if err == nil && m.Request.Operation == AgendaReserve {
				_, err = f.authorize(peer.ID, "in", m.Request)
			}
		default:
			return Packet{}, ErrFederation
		}
		if err == nil {
			_, _ = f.s.db.Exec("UPDATE federation_nodes SET seen=? WHERE id=?", time.Now().UTC().Format(time.RFC3339), peer.ID)
		}
	}
	if err != nil || c.Err() != nil || time.Now().Unix() >= p.Expires {
		return Packet{}, ErrFederation
	}
	return f.pack(p.From, p.ID, FedMessage{Operation: "reply", Reply: r, Status: 200})
}
func (f *Federation) Ping(ctx context.Context, id string) error {
	p, e := f.peer(id)
	if e != nil || !p.Active() {
		return ErrFederation
	}
	_, err := f.exchange(ctx, p, FedMessage{Operation: "ping"})
	return err
}
