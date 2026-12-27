package vaultv3

import (
	"bytes"
	"crypto/rand"
	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
	"sync"
	"time"
)

const (
	Edit   Action = "edit"
	Redeem Action = "redeem"
)

type Editor interface {
	MayChange(Prompt) bool
	Confirm(Prompt) bool
	Audit(Action, bool)
}

// EditRecord требует локального подтверждения. Код удаляется в той же
// транзакции до возврата значения. Запись существующего кода не обновляется.
func (a *Archive) EditRecord(owner string, password []byte, r Receipt, row Record, action Action, gate Editor) ([]byte, error) {
	if !validID(owner) || !validID(row.ID) || gate == nil || action != Edit && action != Redeem {
		return nil, ErrInvalid
	}
	row.Value = bytes.Clone(row.Value)
	defer clear(row.Value)
	p := Prompt{Request{action, "desk", row.ID}, a.space, owner, row.Version}
	success := false
	defer func() { gate.Audit(action, success) }()
	deadline := time.Now().Add(vaultapproval.MaxTTL)
	if !gate.MayChange(p) || !gate.Confirm(p) {
		return nil, ErrInvalid
	}
	var out []byte
	e := a.change(password, r, nil, func() bool { return time.Now().Before(deadline) && gate.MayChange(p) }, func(rows map[string]Record) error {
		old, ok := rows[row.ID]
		if old.Version != row.Version || !time.Now().Before(deadline) || !gate.MayChange(p) {
			return ErrInvalid
		}
		if action == Redeem {
			if !ok || old.Kind != RecoveryCode {
				return ErrInvalid
			}
			out = bytes.Clone(old.Value)
			delete(rows, row.ID)
		} else {
			if ok && (old.Kind != row.Kind || old.Kind == RecoveryCode) {
				return ErrInvalid
			}
			row.Version++
			rows[row.ID] = row
		}
		return nil
	})
	if e != nil {
		clear(out)
		return nil, ErrInvalid
	}
	success = true
	return out, nil
}

// Lifecycle связывает один сеанс с текущим пространством. Смена поколения
// отменяет также разблокировку, начатую до сна или выхода.
type Lifecycle struct {
	mu         sync.Mutex
	generation uint64
	active     *Session
}

func (l *Lifecycle) Lock() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generation++
	if l.active != nil {
		l.active.Lock()
		l.active = nil
	}
}
func (l *Lifecycle) Open(a *Archive, password []byte, ttl time.Duration) (*Session, error) {
	if ttl <= 0 || ttl > 15*time.Minute {
		return nil, ErrInvalid
	}
	l.mu.Lock()
	l.generation++
	g := l.generation
	if l.active != nil {
		l.active.Lock()
		l.active = nil
	}
	l.mu.Unlock()
	b, r, e := a.Backup()
	if e != nil {
		return nil, e
	}
	key, data, e := decodeSnapshot(a.space, r, b, password, false)
	clear(key)
	if e != nil {
		return nil, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	latest, e := a.Head()
	if g != l.generation || e != nil || latest != r {
		clear(data)
		return nil, ErrInvalid
	}
	s := &Session{archive: a, receipt: r, space: a.space, id: rand.Text(), data: data, approvals: vaultapproval.New(), deadline: time.Now().Add(ttl)}
	s.mu.Lock()
	s.timer = time.AfterFunc(ttl, s.Lock)
	s.mu.Unlock()
	l.active = s
	return s, nil
}

// Owns проверяет принадлежность сеанса этому поколению. Срок и блокировку
// сам сеанс повторно проверяет непосредственно перед выдачей.
func (l *Lifecycle) Owns(s *Session) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return s != nil && l.active == s
}
