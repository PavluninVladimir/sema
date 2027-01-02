package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	ProfileMaxBody    = 32 << 20
	profileMaxPayload = ProfileMaxBody + 64<<10
	profileLifetime   = 3 * time.Minute
	profileMaxActive  = 4
	profileMaxHistory = 4096
	profileOperation  = "profile.ui"
)

var ErrProfileTransport = errors.New("связь с сервером профиля недоступна")

var ErrProfileDenied = errors.New("доступ к серверу профиля запрещён")

type profileFrame struct {
	Grant  string `json:"grant,omitempty"`
	ID     string `json:"id"`
	Issued int64  `json:"issued"`
	Offset int    `json:"offset,omitempty"`
	Window int    `json:"window"`
	Total  int    `json:"total,omitempty"`
	Pull   bool   `json:"pull,omitempty"`
	Data   []byte `json:"data,omitempty"`
}

type profileReply struct {
	Total  int    `json:"total,omitempty"`
	Data   []byte `json:"data,omitempty"`
	Denied bool   `json:"denied,omitempty"`
	Busy   bool   `json:"busy,omitempty"`
}

type profileTransfer struct {
	issued   int64
	total    int
	request  []byte
	running  bool
	done     bool
	response []byte
	read     int
}

type profileStream struct {
	mu        sync.Mutex
	handler   func(context.Context, string, []byte) ([]byte, error)
	transfers map[[2]string]*profileTransfer
}

func (e *Engine) SetProfileHTTP(handler func(context.Context, string, []byte) ([]byte, error)) {
	e.profileStream.mu.Lock()
	defer e.profileStream.mu.Unlock()
	e.profileStream.handler = func(ctx context.Context, peer string, raw []byte) ([]byte, error) {
		epoch := e.fullProfile.uiEpoch.Load()
		e.fullProfile.applyMu.Lock()
		defer e.fullProfile.applyMu.Unlock()
		if epoch != e.fullProfile.uiEpoch.Load() || !e.ProfileAccessAllowed(peer) {
			return nil, store.ErrFederation
		}
		return handler(ctx, peer, raw)
	}
}

// Profile frames use base64 inside the model message, whose payload in turn
// uses base64. Reserve room for both envelopes and their fixed metadata.
func profileChunk(limit int) int {
	return min(96<<10, ((limit-2048)*3/4-512)*3/4)
}

func (e *Engine) RequestProfileHTTP(ctx context.Context, peer string, request []byte) ([]byte, error) {
	return e.requestProfileFrames(ctx, peer, profileOperation, "", request, nil)
}

func (e *Engine) requestProfileFrames(ctx context.Context, peer, operation, grant string, request []byte, stillAllowed func() bool) ([]byte, error) {
	if len(request) == 0 || len(request) > profileMaxPayload {
		return nil, store.ErrFederation
	}
	f := e.Federation()
	chunk := profileChunk(f.Limit("bytes"))
	if chunk < 1024 {
		return nil, ErrProfileTransport
	}
	ctx, cancel := context.WithTimeout(ctx, profileLifetime-15*time.Second)
	defer cancel()
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	frame := profileFrame{Grant: grant, ID: hex.EncodeToString(id[:]), Issued: time.Now().Unix(), Total: len(request), Window: chunk}
	exchange := func() (profileReply, error) {
		var reply profileReply
		if stillAllowed != nil && !stillAllowed() {
			return reply, store.ErrFederation
		}
		raw, _ := json.Marshal(frame)
		replyRaw, err := f.ModelRequest(ctx, peer, operation, raw)
		if err != nil || len(replyRaw) > f.Limit("bytes") || store.Strict(replyRaw, &reply, 4) != nil {
			return reply, ErrProfileTransport
		}
		return reply, nil
	}
	var reply profileReply
	for frame.Offset < frame.Total {
		end := min(frame.Total, frame.Offset+chunk)
		frame.Data = request[frame.Offset:end]
		var err error
		reply, err = exchange()
		if reply.Denied {
			if operation == fullProfileOperation {
				return nil, errFullProfileGrant
			}
			return nil, ErrProfileDenied
		}
		if err != nil {
			return nil, ErrProfileTransport
		}
		if reply.Busy {
			return nil, store.ErrFederation
		}
		frame.Offset = end
	}
	total := reply.Total
	if total < 1 || total > profileMaxPayload || len(reply.Data) == 0 || len(reply.Data) > total {
		return nil, ErrProfileTransport
	}
	result := make([]byte, 0, total)
	result = append(result, reply.Data...)
	frame.Pull, frame.Total, frame.Data = true, 0, nil
	for len(result) < total {
		frame.Offset = len(result)
		reply, err := exchange()
		if reply.Denied {
			return nil, ErrProfileDenied
		}
		if err != nil || reply.Busy || reply.Total != total || len(reply.Data) == 0 || len(reply.Data) > total-len(result) {
			return nil, ErrProfileTransport
		}
		result = append(result, reply.Data...)
	}
	return result, nil
}

func (e *Engine) receiveProfile(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	if !e.ProfileAccessAllowed(peer) {
		return json.Marshal(profileReply{Denied: true})
	}
	chunk := profileChunk(e.Federation().Limit("bytes"))
	reply, err := e.profileStream.receive(ctx, peer, raw, chunk, time.Now(), e.ProfileAccessAllowed)
	if err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

func (s *profileStream) receive(ctx context.Context, peer string, raw []byte, chunk int, now time.Time, allowed func(string) bool) (profileReply, error) {
	var frame profileFrame
	if chunk < 1024 || len(raw) > (chunk+2)/3*4+512 || store.Strict(raw, &frame, 4) != nil {
		return profileReply{}, store.ErrFederation
	}
	if len(frame.ID) != 32 {
		return profileReply{}, store.ErrFederation
	}
	id, err := hex.DecodeString(frame.ID)
	if err != nil || hex.EncodeToString(id) != frame.ID {
		return profileReply{}, store.ErrFederation
	}
	issued := time.Unix(frame.Issued, 0)
	if issued.Before(now.Add(-profileLifetime)) || issued.After(now.Add(15*time.Second)) || frame.Offset < 0 || frame.Window < 1024 || frame.Window > 96<<10 {
		return profileReply{}, store.ErrFederation
	}
	key := [2]string{peer, frame.Grant + frame.ID}
	s.mu.Lock()
	reply, request, handler, err := s.advance(key, frame, chunk, now)
	s.mu.Unlock()
	if err != nil || handler == nil {
		return reply, err
	}
	if ctx.Err() != nil || !allowed(peer) {
		err = store.ErrFederation
	}
	var response []byte
	if err == nil {
		response, err = handler(ctx, peer, request.request)
	}
	s.mu.Lock()
	request.request = nil
	request.running = false
	request.done = true
	if err == nil && ctx.Err() == nil && len(response) > 0 && len(response) <= profileMaxPayload {
		request.response = response
		reply = request.next(min(chunk, frame.Window))
	}
	s.mu.Unlock()
	if reply.Total == 0 || !allowed(peer) {
		return profileReply{}, store.ErrFederation
	}
	return reply, nil
}

// advance is called with the stream lock held. It claims the request before
// releasing the lock so concurrent or replayed final frames cannot execute it.
func (s *profileStream) advance(key [2]string, frame profileFrame, chunk int, now time.Time) (profileReply, *profileTransfer, func(context.Context, string, []byte) ([]byte, error), error) {
	reject := func() (profileReply, *profileTransfer, func(context.Context, string, []byte) ([]byte, error), error) {
		return profileReply{}, nil, nil, store.ErrFederation
	}
	if s.transfers == nil {
		s.transfers = make(map[[2]string]*profileTransfer)
	}
	active := 0
	for k, t := range s.transfers {
		if !t.running && time.Unix(t.issued, 0).Before(now.Add(-profileLifetime)) {
			delete(s.transfers, k)
		} else if t.running || !t.done || len(t.response) > 0 {
			active++
		}
	}
	t := s.transfers[key]
	if t != nil && t.issued != frame.Issued {
		return reject()
	}
	if frame.Pull {
		if frame.Total != 0 || len(frame.Data) != 0 || t == nil || !t.done || len(t.response) == 0 || frame.Offset != t.read {
			return reject()
		}
		return t.next(min(chunk, frame.Window)), nil, nil, nil
	}
	if frame.Total < 1 || frame.Total > profileMaxPayload || frame.Offset > frame.Total || len(frame.Data) == 0 ||
		len(frame.Data) > chunk || len(frame.Data) > frame.Total-frame.Offset || s.handler == nil {
		return reject()
	}
	if t == nil {
		if frame.Offset != 0 {
			return reject()
		}
		if active >= profileMaxActive || len(s.transfers) >= profileMaxHistory {
			return profileReply{Busy: true}, nil, nil, nil
		}
		t = &profileTransfer{issued: frame.Issued, total: frame.Total}
		s.transfers[key] = t
	}
	if t.done || t.running || t.total != frame.Total || len(t.request) != frame.Offset {
		return reject()
	}
	t.request = append(t.request, frame.Data...)
	if len(t.request) < t.total {
		return profileReply{}, nil, nil, nil
	}
	t.running = true
	return profileReply{}, t, s.handler, nil
}

func (t *profileTransfer) next(chunk int) profileReply {
	end := min(len(t.response), t.read+chunk)
	reply := profileReply{Total: len(t.response), Data: t.response[t.read:end]}
	t.read = end
	if t.read == len(t.response) {
		t.response = nil
	}
	return reply
}

func (s *profileStream) discard(peer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.transfers {
		if key[0] == peer {
			delete(s.transfers, key)
		}
	}
}
