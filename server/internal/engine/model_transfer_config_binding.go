package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ModelInvocationBinding identifies a configured routed model. A matching
// display name alone cannot authorize an invocation on another machine.
func (e *Engine) ModelInvocationBinding(name string) string {
	if name == "embed" {
		if model := e.embedder; model != nil {
			return e.modelInvocationBinding("embeddings", name, "openai", model.BaseURL, model.Model)
		}
		return ""
	}
	c, ok := e.modelConfOf(name)
	if !ok || c.ClientMissing || !e.hasProvider(name) {
		return ""
	}
	return e.modelInvocationBinding("completion", name, c.Type, c.BaseURL, c.Model)
}

func (e *Engine) modelInvocationBinding(operation, name, kind, base, id string) string {
	endpoint := modelTransferEndpoint(kind, base)
	if endpoint == "" || id == "" || e.secretMask(name+"\n"+endpoint+"\n"+id) != "" {
		return ""
	}
	// The catalog label is a local credential lookup key, separate from the
	// physical destination. The protocol binds to the destination and model ID.
	raw, _ := json.Marshal([]string{"sema/model-binding/v1", operation, name, kind, endpoint, id})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
