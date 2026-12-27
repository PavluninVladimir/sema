// Package vaultapproval хранит подтверждения владельца в памяти ядра.
package vaultapproval

import (
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

const MaxTTL = time.Minute

var (
	ErrInvalidRequest = errors.New("invalid approval request")
	ErrDenied         = errors.New("approval denied")
)

// Operation строит доверенный исполнитель по фактическому запросу.
// Parameters содержит каноническое представление параметров без секретов.
type Operation struct {
	SpaceID, InitiatorID, TargetID, OperationID     string
	Parameters, SecretRef, SecretVersion, SessionID string
}
type approval struct {
	operation Operation
	expiresAt time.Time
}

type Store struct {
	mu      sync.Mutex
	pending map[string]approval
	now     func() time.Time
}

func New() *Store { return &Store{pending: make(map[string]approval), now: time.Now} }

// Issue вызывается ядром только после проверки политики и подтверждения владельца.
func (s *Store) Issue(op Operation, ttl time.Duration) (string, error) {
	if ttl <= 0 || ttl > MaxTTL || op.SpaceID == "" || op.InitiatorID == "" || op.TargetID == "" || op.OperationID == "" || op.SecretRef == "" || op.SecretVersion == "" || op.SessionID == "" {
		return "", ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, entry := range s.pending {
		if !now.Before(entry.expiresAt) {
			delete(s.pending, id)
		}
	}
	for {
		id := rand.Text()
		if _, exists := s.pending[id]; !exists {
			s.pending[id] = approval{op, now.Add(ttl)}
			return id, nil
		}
	}
}

// Consume погашает разрешение до запуска. Подмена также требует нового согласования.
func (s *Store) Consume(id string, op Operation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pending[id]
	delete(s.pending, id)
	if !ok || entry.operation != op || !s.now().Before(entry.expiresAt) {
		return ErrDenied
	}
	return nil
}

// RevokeSession отзывает выданные разрешения. Выдачу новых останавливает владелец сессии.
func (s *Store) RevokeSession(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range s.pending {
		if entry.operation.SessionID == session {
			delete(s.pending, id)
		}
	}
}
