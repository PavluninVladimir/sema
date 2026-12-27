package vaultv3

import (
	"bytes"
	"context"
	"strconv"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
)

type Action string

const (
	View           Action = "view"
	GenerateCode   Action = "totp"
	RestartService Action = "restart-service"
)

// Request is constructed in the trusted core, never decoded from a module
// or model. Target is a registered local ID, not a command, URL or path.
type Request struct {
	Action      Action
	Target, Ref string
}
type Prompt struct {
	Request
	Space, Owner string
	Version      uint64
}

type Rights struct {
	LocalOwner, View, Use, SSH, NoSudo bool
}

// LocalGate is installed by trusted code. Check must resolve the authenticated
// principal, current secret version and immutable target binding every time.
// Confirm must verify OS user presence for this exact prompt.
type LocalGate interface {
	Check(Prompt) Rights
	Confirm(Prompt) bool
	// Deliver is a bounded local handoff. It must not retain the buffer, block
	// on network I/O, log values, or return a raw downstream error.
	Deliver(Prompt, []byte) bool
	Audit(Action, bool)
}
type Broker struct {
	session *Session
	owner   string
	gate    LocalGate
}

func NewBroker(s *Session, owner string, g LocalGate) (*Broker, error) {
	if s == nil || !validID(owner) || g == nil {
		return nil, ErrInvalid
	}
	return &Broker{s, owner, g}, nil
}

func allowed(p Prompt, r Rights) bool {
	if !r.LocalOwner {
		return false
	}
	switch p.Action {
	case View:
		return p.Target == "desk" && r.View
	case GenerateCode:
		return p.Target == "desk" && r.Use
	case RestartService:
		return p.Target != "desk" && r.Use && r.SSH && !r.NoSudo
	}
	return false
}

func (s *Session) describe(req Request, owner string) (Prompt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.activeLocked(s.space) || !validID(req.Ref) || !validID(req.Target) {
		return Prompt{}, false
	}
	rows, e := unpack(s.data)
	if e != nil {
		return Prompt{}, false
	}
	row, ok := rows[req.Ref]
	if !ok {
		return Prompt{}, false
	}
	switch req.Action {
	case View:
		if row.Kind != Password && row.Kind != Note && row.Kind != File {
			return Prompt{}, false
		}
	case GenerateCode:
		if row.Kind != Authenticator {
			return Prompt{}, false
		}
	case RestartService:
		if row.Kind != Password {
			return Prompt{}, false
		}
	default:
		return Prompt{}, false
	}
	return Prompt{req, s.space, owner, row.Version}, true
}

// Run has no generic command, raw secret result or retry. A failed
// delivery leaves the approval spent, including an uncertain outcome.
func (b *Broker) Run(req Request) error {
	return b.RunContext(context.Background(), req)
}
func (b *Broker) RunContext(ctx context.Context, req Request) error {
	deadline := time.Now().Add(vaultapproval.MaxTTL)
	if ctx.Err() != nil {
		return vaultapproval.ErrDenied
	}
	p, ok := b.session.describe(req, b.owner)
	if !ok {
		return vaultapproval.ErrDenied
	}
	success := false
	defer func() { b.gate.Audit(p.Action, success) }()
	if !allowed(p, b.gate.Check(p)) || !b.gate.Confirm(p) || ctx.Err() != nil || !time.Now().Before(deadline) {
		return vaultapproval.ErrDenied
	}
	op := vaultapproval.Operation{SpaceID: p.Space, InitiatorID: b.owner, TargetID: p.Target, OperationID: string(p.Action), SecretRef: p.Ref, SecretVersion: strconv.FormatUint(p.Version, 10)}
	token, e := b.session.authorize(op)
	if e != nil {
		return vaultapproval.ErrDenied
	}
	if !allowed(p, b.gate.Check(p)) || ctx.Err() != nil {
		_ = b.session.approvals.Consume(token, op)
		return vaultapproval.ErrDenied
	}
	var value []byte
	defer func() { clear(value) }()
	err := b.session.use(token, op, func(data []byte) error {
		rows, e := unpack(data)
		if e != nil || rows[p.Ref].Version != p.Version {
			return vaultapproval.ErrDenied
		}
		if p.Action == GenerateCode {
			value, e = currentCode(rows[p.Ref].Value, time.Now())
			if e != nil {
				return vaultapproval.ErrDenied
			}
		} else {
			value = bytes.Clone(rows[p.Ref].Value)
		}
		return nil
	})
	if err != nil || ctx.Err() != nil || !time.Now().Before(deadline) {
		return vaultapproval.ErrDenied
	}
	b.session.mu.Lock()
	active := b.session.activeLocked(p.Space)
	b.session.mu.Unlock()
	if !active || !b.gate.Deliver(p, value) {
		return vaultapproval.ErrDenied
	}
	success = true
	return nil
}
