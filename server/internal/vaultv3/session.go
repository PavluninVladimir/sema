package vaultv3

import (
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
)

// Session owns the decrypted snapshot. Only trusted, synchronous local code
// may borrow its bytes. No password, recovery key or KEK is kept here.
type Session struct {
	archive   *Archive
	receipt   Receipt
	mu        sync.Mutex
	space, id string
	data      []byte
	approvals *vaultapproval.Store
	deadline  time.Time
	timer     *time.Timer
	registry  *sessionRegistry
	opening   opening
}

// Unlock starts a non-renewable session. The owner must call Lock on system
// sleep, logout and workspace changes, even when the timer has not fired.
func Unlock(space string, anchor Anchor, blob, password []byte, lifetime time.Duration) (*Session, error) {
	if lifetime <= 0 || lifetime > 15*time.Minute {
		return nil, ErrInvalid
	}
	attempt := localSessions.begin()
	data, err := Open(space, anchor, blob, password)
	if err != nil {
		return nil, err
	}
	return localSessions.attach(&Session{space: space, data: data}, attempt, lifetime)
}

func (s *Session) Lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}
func (s *Session) closeLocked() {
	if s.id == "" {
		return
	}
	s.timer.Stop()
	s.approvals.RevokeSession(s.id)
	clear(s.data)
	s.data = nil
	s.id = ""
	s.registry.mu.Lock()
	delete(s.registry.sessions, s)
	s.registry.mu.Unlock()
}
func (s *Session) activeLocked(space string) bool {
	if s.id == "" || space != s.space {
		s.closeLocked()
		return false
	}
	if s.archive != nil {
		r, e := s.archive.Head()
		if e != nil || r != s.receipt {
			s.closeLocked()
			return false
		}
	}
	s.registry.mu.Lock()
	current := s.registry.generation == s.opening.generation
	s.registry.mu.Unlock()
	if !current || !s.validTime(time.Now()) {
		s.closeLocked()
		return false
	}
	return true
}

// authorize is only called after local owner confirmation.
func (s *Session) authorize(op vaultapproval.Operation) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.activeLocked(op.SpaceID) {
		return "", vaultapproval.ErrDenied
	}
	op.SessionID = s.id
	return s.approvals.Issue(op, min(time.Until(s.deadline), vaultapproval.MaxTTL))
}

// use consumes authorization before exposing data. The callback must not
// retain bytes, perform blocking I/O or call back into the session.
func (s *Session) use(token string, op vaultapproval.Operation, fn func([]byte) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.activeLocked(op.SpaceID) {
		return vaultapproval.ErrDenied
	}
	op.SessionID = s.id
	if err := s.approvals.Consume(token, op); err != nil {
		return err
	}
	return fn(s.data)
}
