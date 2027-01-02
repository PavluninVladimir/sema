package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestModelInvocationChecksBeforeCallingProvider(t *testing.T) {
	fake := &fakeProvider{answer: "ready"}
	e, st := newTestEngine(t, "test-model", fake)
	ctx := context.Background()
	req := modelInvocation{Kind: "text", Model: "test-model", Prompt: "Ready?", Class: store.ClassPlain, Consumer: "chat:1"}
	call := func(ctx context.Context, req modelInvocation) (modelInvocationResult, error) {
		t.Helper()
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := e.serveModelInvocation(ctx, data)
		if err != nil {
			return modelInvocationResult{}, err
		}
		var out modelInvocationResult
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out, nil
	}

	out, err := call(ctx, req)
	if err != nil || out.Text != "ready" || fake.calls != 1 {
		t.Fatalf("server call: %+v, %v, %d calls", out, err, fake.calls)
	}

	unregistered := req
	unregistered.Model = "https://example.invalid"
	if out, err := call(ctx, unregistered); err != nil || out.Error != "provider" || fake.calls != 1 {
		t.Fatalf("unregistered model: %+v, %v, %d calls", out, err, fake.calls)
	}

	secret := req
	secret.Prompt = "скан паспорта во вложении"
	if out, err := call(ctx, secret); err != nil || out.Error != "privacy" {
		t.Fatalf("server secret check: %+v, %v", out, err)
	}

	if out, err := call(llm.WithLocalModels(ctx, func() bool { return true }), req); err != nil || out.Error != "local" {
		t.Fatalf("server local-only check: %+v, %v", out, err)
	}
	if out, err := e.serveModelInvocation(ctx, make([]byte, maxModelInvocationSize+1)); err != nil || string(out) != `{"error":"size"}` {
		t.Fatalf("server size check: %s, %v", out, err)
	}
	if err := st.AddBudget(&store.Budget{Consumer: "chat:1", Kind: "tokens", Period: "day", Limit: 1, Action: "warn"}); err != nil {
		t.Fatal(err)
	}
	if out, err := call(ctx, req); err != nil || out.Error != "budget" || fake.calls != 1 {
		t.Fatalf("server exhausted budget: %+v, %v, %d calls", out, err, fake.calls)
	}
}

func TestModelInvocationRejectsPrivateAndOversizeBeforeSending(t *testing.T) {
	fake := &fakeProvider{answer: "a local call must not happen"}
	e, _ := newTestEngine(t, "test-model", fake)
	ctx := context.Background()
	req := modelInvocation{Kind: "text", Model: "test-model", Prompt: "Ready?"}

	if _, err := e.requestModelInvocation(llm.WithClass(ctx, store.ClassSecret), req); !errors.Is(err, errDelegatedPrivacy) {
		t.Fatalf("classified content: %v", err)
	}
	req.Prompt = strings.Repeat("x", maxModelInvocationSize)
	if _, err := e.requestModelInvocation(ctx, req); !errors.Is(err, errDelegatedSize) {
		t.Fatalf("encoded request size: %v", err)
	}
	if fake.calls != 0 {
		t.Fatalf("delegation used local provider %d times", fake.calls)
	}
}

func TestDelegatedProviderDoesNotUseLocalProviderAfterRouteChange(t *testing.T) {
	fake := &fakeProvider{answer: "local"}
	e, _ := newTestEngine(t, "test-model", fake)
	p := &gate{e: e, Provider: fake, name: "test-model", delegated: true}
	if _, err := p.Complete(context.Background(), "Ready?"); err == nil || fake.calls != 0 {
		t.Fatalf("delegated call: %v, %d local calls", err, fake.calls)
	}
}
