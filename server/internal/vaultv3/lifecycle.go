package vaultv3

import (
	"crypto/rand"
	"io"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/vaultapproval"
)

// One process serves one Desk workspace. Both Unlock and Lifecycle.Open
// register here. Never wait for a session while holding the registry mutex.
type sessionRegistry struct {
	mu         sync.Mutex
	generation uint64
	sessions   map[*Session]struct{}
	stopped    bool
}

var localSessions sessionRegistry

type opening struct {
	generation uint64
	started    time.Time
}

func (r *sessionRegistry) begin() opening {
	r.mu.Lock()
	defer r.mu.Unlock()
	return opening{r.generation, time.Now()}
}

// A monotonic clock can pause during suspend. Also invalidate on a large
// wall-clock adjustment rather than extending a session across that gap.
func clockGap(start, now time.Time) bool {
	wall := now.Round(0).Sub(start.Round(0))
	return discontinuity(wall, now.Sub(start))
}

func discontinuity(wall, elapsed time.Duration) bool {
	return (wall - elapsed).Abs() >= 500*time.Millisecond
}

func (r *sessionRegistry) attach(s *Session, attempt opening, ttl time.Duration) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || attempt.generation != r.generation || clockGap(attempt.started, time.Now()) {
		clear(s.data)
		s.data = nil
		return nil, ErrInvalid
	}
	if r.sessions == nil {
		r.sessions = make(map[*Session]struct{})
	}
	s.registry = r
	s.opening = attempt
	s.id = rand.Text()
	s.approvals = vaultapproval.New()
	s.deadline = time.Now().Add(ttl)
	s.timer = time.AfterFunc(min(time.Second, ttl), s.checkClock)
	r.sessions[s] = struct{}{}
	return s, nil
}

func (r *sessionRegistry) revoke(stop bool) {
	r.mu.Lock()
	r.generation++
	r.stopped = r.stopped || stop
	active := make([]*Session, 0, len(r.sessions))
	for s := range r.sessions {
		active = append(active, s)
	}
	r.mu.Unlock()
	for _, s := range active {
		s.Lock()
	}
}

// Shutdown blocks both new and in-flight unlocks while the server exits.
func Shutdown() { localSessions.revoke(true) }

// WatchDesk drains a private parent-to-child pipe. Every byte means "lock";
// no command, password, workspace name or key can travel back to the caller.
// EOF (including a crashed parent) permanently closes this process's sessions.
func WatchDesk(input io.Reader) { localSessions.watch(input) }
func (r *sessionRegistry) watch(input io.Reader) {
	defer r.revoke(true)
	var events [128]byte
	for {
		n, err := input.Read(events[:])
		if err != nil {
			return
		}
		if n > 0 {
			r.revoke(false)
		}
	}
}

// Check for suspend even without a native event, e.g. on Linux or after a
// missed notification. The same check runs synchronously on every access.
func (s *Session) checkClock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == "" {
		return
	}
	if !s.validTime(time.Now()) {
		s.closeLocked()
		return
	}
	s.timer.Reset(min(time.Second, time.Until(s.deadline)))
}

func (s *Session) validTime(now time.Time) bool {
	return now.Before(s.deadline) && !clockGap(s.opening.started, now)
}
