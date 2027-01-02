package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProfileStreamReplayAndPeerBinding(t *testing.T) {
	now := time.Now()
	const chunk = 1024
	payload := bytes.Repeat([]byte{0, '\n', 255}, chunk)
	entered := make(chan struct{})
	resume := make(chan struct{})
	calls := 0
	s := &profileStream{handler: func(_ context.Context, peer string, body []byte) ([]byte, error) {
		calls++
		if peer != "desk" || !bytes.Equal(body, payload) {
			t.Error("profile handler received wrong peer or data")
		}
		close(entered)
		<-resume
		return payload, nil
	}}
	dispatch := func(ctx context.Context, peer string, f profileFrame, stamp time.Time) (profileReply, error) {
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return s.receive(ctx, peer, data, chunk, stamp, func(string) bool { return true })
	}
	frame := profileFrame{ID: strings.Repeat("a", 32), Issued: now.Unix(), Total: len(payload), Window: chunk}
	step := func(peer string, f profileFrame, stamp time.Time) profileReply {
		t.Helper()
		reply, err := dispatch(t.Context(), peer, f, stamp)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	deny := func(peer string, f profileFrame, stamp time.Time) {
		t.Helper()
		if _, err := dispatch(t.Context(), peer, f, stamp); !errors.Is(err, store.ErrFederation) {
			t.Fatalf("frame was not denied: %v", err)
		}
	}
	write := frame
	write.Data = payload[:chunk]
	step("desk", write, now)
	deny("desk", write, now)
	write.Offset, write.Data = chunk, payload[chunk:2*chunk]
	deny("other", write, now)
	step("desk", write, now)
	final := write
	final.Offset, final.Data = 2*chunk, payload[2*chunk:]
	type result struct {
		reply profileReply
		err   error
	}
	resultCh := make(chan result, 1)
	go func() {
		reply, err := dispatch(t.Context(), "desk", final, now)
		resultCh <- result{reply, err}
	}()
	<-entered
	deny("desk", final, now)
	close(resume)
	first := <-resultCh
	if first.err != nil || first.reply.Total != len(payload) || !bytes.Equal(first.reply.Data, payload[:chunk]) {
		t.Fatalf("wrong first response frame: %v", first.err)
	}
	pull := profileFrame{ID: frame.ID, Issued: frame.Issued, Pull: true, Offset: chunk, Window: chunk}
	deny("other", pull, now)
	second := step("desk", pull, now)
	if !bytes.Equal(second.Data, payload[chunk:2*chunk]) {
		t.Fatal("wrong continuation frame")
	}
	deny("desk", pull, now)
	pull.Offset = 2 * chunk
	last := step("desk", pull, now)
	if !bytes.Equal(last.Data, payload[2*chunk:]) {
		t.Fatal("wrong last frame")
	}
	deny("desk", final, now)
	frame.Data = payload[:chunk]
	deny("desk", frame, now.Add(profileLifetime+time.Second))
	if calls != 1 {
		t.Fatalf("profile handler ran %d times", calls)
	}
}

func TestProfileStreamCancellationAndRevocation(t *testing.T) {
	now := time.Now()
	const chunk = 1024
	frame := profileFrame{ID: strings.Repeat("a", 32), Issued: now.Unix(), Total: 1, Window: chunk, Data: []byte{1}}
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	s := &profileStream{handler: func(context.Context, string, []byte) ([]byte, error) {
		t.Fatal("cancelled or revoked request ran the handler")
		return nil, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.receive(ctx, "desk", raw, chunk, now, func(string) bool { return true }); !errors.Is(err, store.ErrFederation) {
		t.Fatalf("cancelled frame error %v", err)
	}
	if _, err := s.receive(t.Context(), "desk", raw, chunk, now, func(string) bool { return true }); !errors.Is(err, store.ErrFederation) {
		t.Fatalf("cancelled write was replayable: %v", err)
	}
	if _, err := s.receive(t.Context(), "revoked", raw, chunk, now, func(string) bool { return false }); !errors.Is(err, store.ErrFederation) {
		t.Fatalf("revoked frame error %v", err)
	}
}
