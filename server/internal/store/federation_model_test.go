package store

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFederationModelExchange(t *testing.T) {
	a, b, _ := linked(t)
	ctx := context.Background()
	payload := []byte{0, 0xff, 1, 0x7f}
	for _, direction := range [][2]*Federation{{a, b}, {b, a}} {
		src, dst := direction[0], direction[1]
		srcID, dstID := node(t, src).ID, node(t, dst).ID
		if got := src.ModelPeers(); len(got) != 1 || got[0] != (ModelPeer{ID: dstID, Name: "relay", Online: true}) {
			t.Fatalf("ModelPeers = %+v", got)
		}
		dst.SetModelHandler(func(ctx context.Context, peer, op string, raw []byte) ([]byte, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("request missing deadline")
			}
			if peer != srcID || op != "invoke" || !bytes.Equal(raw, payload) {
				t.Fatalf("handler received (%q, %q, %x)", peer, op, raw)
			}
			return raw, nil
		})
		reply, err := src.ModelRequest(ctx, dstID, "invoke", payload)
		fedCheck(t, err)
		if !bytes.Equal(reply, payload) {
			t.Fatalf("reply = %x; want %x", reply, payload)
		}
	}
}

func TestFederationModelTransportRefusals(t *testing.T) {
	a, b := testFed(t), testFed(t)
	fedNet(t, a, b)
	ctx := context.Background()
	na, nb := node(t, a), node(t, b)
	calls := 0
	b.SetModelHandler(func(context.Context, string, string, []byte) ([]byte, error) {
		calls++
		return nil, nil
	})
	group, err := a.NewGroup("models")
	fedCheck(t, err)
	code, err := a.Invite("relay", group, time.Minute)
	fedCheck(t, err)
	_, err = b.Join(ctx, "relay", code)
	fedCheck(t, err)

	requireDenied := func(op string) {
		t.Helper()
		if _, err := a.ModelRequest(ctx, nb.ID, op, nil); !errors.Is(err, ErrFederation) {
			t.Fatalf("ModelRequest(%q) error = %v", op, err)
		}
	}
	requireDenied("preview")
	fedCheck(t, a.Confirm(ctx, nb.ID, nb.Fingerprint()))
	requireDenied("preview")
	fedCheck(t, b.Confirm(ctx, na.ID, na.Fingerprint()))
	requireDenied("other")

	b.Online = func(string) bool { return false }
	if peers := b.ModelPeers(); len(peers) != 1 || peers[0].Online {
		t.Fatalf("offline peers = %+v", peers)
	}
	if _, err := b.ModelRequest(ctx, na.ID, "invoke", nil); !errors.Is(err, ErrFWait) {
		t.Fatalf("offline ModelRequest error = %v", err)
	}

	from, err := b.peer(na.ID)
	fedCheck(t, err)
	for _, req := range []*modelMessage{
		nil,
		{Operation: "invoke", Binding: strings.Repeat("0", 64)},
		{Operation: "arbitrary", Binding: from.Token},
	} {
		p, err := a.pack(nb, uuid.NewString(), FedMessage{Operation: "model.rpc", Model: req})
		fedCheck(t, err)
		if _, err = b.Receive(ctx, "relay", p); !errors.Is(err, ErrFederation) {
			t.Fatalf("Receive(%+v) error = %v", req, err)
		}
	}
	p, err := a.pack(nb, uuid.NewString(), FedMessage{Operation: "model.rpc", Model: &modelMessage{Operation: "invoke", Binding: from.Token}})
	fedCheck(t, err)
	fedCheck(t, b.s.SaveAgent(&Agent{Name: "other", State: AgentOK, Fingerprint: "other", Allowed: []string{"обмен"}}))
	wrongAgent, err := a.pack(nb, uuid.NewString(), FedMessage{Operation: "model.rpc", Model: &modelMessage{Operation: "invoke", Binding: from.Token}})
	fedCheck(t, err)
	if _, err = b.Receive(ctx, "other", wrongAgent); !errors.Is(err, ErrFederation) {
		t.Fatalf("wrong agent Receive error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("handler called for rejected requests %d times", calls)
	}
	_, err = b.Receive(ctx, "relay", p)
	fedCheck(t, err)
	if _, err = b.Receive(ctx, "relay", p); !errors.Is(err, ErrFConflict) {
		t.Fatalf("replayed Receive error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("handler called %d times; want 1", calls)
	}

	fedCheck(t, b.s.SaveAgent(&Agent{Name: "relay", State: AgentOK, Fingerprint: "local"}))
	if peers := b.ModelPeers(); len(peers) != 0 {
		t.Fatalf("peers without permission = %+v", peers)
	}
	p, err = a.pack(nb, uuid.NewString(), FedMessage{Operation: "model.rpc", Model: &modelMessage{Operation: "invoke", Binding: from.Token}})
	fedCheck(t, err)
	if _, err = b.Receive(ctx, "relay", p); !errors.Is(err, ErrFederation) {
		t.Fatalf("Receive without permission error = %v", err)
	}
	fedCheck(t, b.s.SaveAgent(&Agent{Name: "relay", State: AgentOK, Fingerprint: "rotated", Allowed: []string{"обмен"}}))
	p, err = a.pack(nb, uuid.NewString(), FedMessage{Operation: "model.rpc", Model: &modelMessage{Operation: "invoke", Binding: from.Token}})
	fedCheck(t, err)
	if _, err = b.Receive(ctx, "relay", p); !errors.Is(err, ErrFederation) {
		t.Fatalf("Receive with replaced certificate error = %v", err)
	}
	fedCheck(t, a.Revoke(nb.ID))
	requireDenied("preview")
	if calls != 1 {
		t.Fatalf("handler called %d times; want 1", calls)
	}
}

func TestProfileFramesHaveTheirOwnQuota(t *testing.T) {
	a, b, _ := linked(t)
	ctx := context.Background()
	from, to := node(t, a), node(t, b)
	fedCheck(t, b.SetLimit("rate", 1))
	// The pairing handshakes may already occupy the normal quota.
	_, err := b.s.db.Exec("DELETE FROM federation_attempts")
	fedCheck(t, err)
	b.SetModelHandler(func(context.Context, string, string, []byte) ([]byte, error) {
		return []byte("ok"), nil
	})
	_, err = a.ModelRequest(ctx, to.ID, "profile.ui", nil)
	if err == nil {
		t.Fatal("profile stream worked without a grant")
	}
	fedCheck(t, b.SetProfileAccess(from.ID, true))
	_, err = a.ModelRequest(ctx, to.ID, "profile.status", nil)
	fedCheck(t, err)
	for range 2 {
		_, err = a.ModelRequest(ctx, to.ID, "profile.ui", nil)
		fedCheck(t, err)
	}
	if _, err = a.ModelRequest(ctx, to.ID, "profile.status", nil); err == nil {
		t.Fatal("regular operations were not rate limited")
	}
}
