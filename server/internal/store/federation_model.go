package store

import (
	"context"
	"time"
)

type ModelPeer struct {
	ID, Name string
	Online   bool
}

type modelMessage struct {
	Operation string
	Binding   string
	Payload   []byte
}

func modelOperation(op string) bool {
	switch op {
	case ProfileMemoryCopyOperation, "profile.ui", "profile.full", "profile.status", "mail.offer", "mail.import", "mail.probe", "mail.pull", "preview", "claim", "sync", "pull", "release", "invoke", "probe", "status", "commit", "abort", "keys":
		return true
	}
	return false
}

// SetModelHandler installs the endpoint for model requests. The peer ID is
// the authenticated caller's identity in this federation. Each operation's
// authorization and business rules belong in the handler.
func (f *Federation) SetModelHandler(handler func(context.Context, string, string, []byte) ([]byte, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modelHandler = handler
}

func (f *Federation) modelChannelEnabled() bool {
	return f.Enabled != nil && f.Enabled() && f.s.SecretsEncrypted()
}

func (f *Federation) modelPeerAllowed(p FedPeer) bool {
	if !p.Active() || !p.FedNode.valid() || !f.modelChannelEnabled() {
		return false
	}
	cert, err := f.agent(p.Agent)
	return err == nil && cert == p.Cert
}

func (f *Federation) modelBindingActive(p FedPeer) bool {
	current, err := f.peer(p.ID)
	return err == nil && current.Token == p.Token && current.FedNode == p.FedNode &&
		current.Agent == p.Agent && current.Cert == p.Cert && f.modelPeerAllowed(current)
}

func (f *Federation) ModelPeers() []ModelPeer {
	if !f.modelChannelEnabled() {
		return nil
	}
	peers, err := f.Peers()
	if err != nil {
		return nil
	}
	out := make([]ModelPeer, 0, len(peers))
	for _, p := range peers {
		if f.modelPeerAllowed(p) {
			out = append(out, ModelPeer{ID: p.ID, Name: p.Agent, Online: f.Relay != nil && f.Online != nil && f.Online(p.Agent)})
		}
	}
	return out
}

func (f *Federation) ModelRequest(ctx context.Context, peerID, op string, payload []byte) ([]byte, error) {
	if !modelOperation(op) || len(payload) > f.Limit("bytes") {
		return nil, ErrFederation
	}
	p, err := f.peer(peerID)
	if err != nil || !f.modelPeerAllowed(p) {
		return nil, ErrFederation
	}
	if f.Relay == nil || (f.Online != nil && !f.Online(p.Agent)) {
		return nil, ErrFWait
	}
	reply, err := f.exchange(ctx, p, FedMessage{
		Operation: "model.rpc",
		Model:     &modelMessage{Operation: op, Binding: p.Token, Payload: payload},
	})
	if err != nil {
		return nil, err
	}
	if reply.Status != "model.ok" || !f.modelBindingActive(p) {
		return nil, ErrFederation
	}
	return reply.Model, nil
}

func (f *Federation) receiveModel(ctx context.Context, p FedPeer, req *modelMessage, expires int64) (Reply, error) {
	if req == nil || !modelOperation(req.Operation) || req.Binding != p.Token || !f.modelBindingActive(p) {
		return Reply{}, ErrFederation
	}
	f.mu.Lock()
	handler := f.modelHandler
	f.mu.Unlock()
	if handler == nil {
		return Reply{}, ErrFederation
	}
	ctx, cancel := context.WithDeadline(ctx, time.Unix(expires, 0))
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	raw, err := handler(ctx, p.ID, req.Operation, req.Payload)
	if err != nil || ctx.Err() != nil || len(raw) > f.Limit("bytes") || !f.modelBindingActive(p) {
		return Reply{}, ErrFederation
	}
	return Reply{Status: "model.ok", Model: raw}, nil
}

// MailBinding identifies the authenticated pairing without exposing its token.
func (f *Federation) MailBinding(id string) string {
	p, err := f.peer(id)
	if err != nil || !f.modelPeerAllowed(p) || p.Token == "" {
		return ""
	}
	return hash([]byte("mail-binding/" + p.Token))
}
