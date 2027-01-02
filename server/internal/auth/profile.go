package auth

import (
	"context"
	"net/http"
)

type profilePeerKey struct{}

// WithProfilePeer marks a dispatch that already passed federation authentication.
// The API admits only profile operations before creating this context.
func WithProfilePeer(ctx context.Context, peer string) context.Context {
	return context.WithValue(ctx, profilePeerKey{}, peer)
}

func ProfilePeer(r *http.Request) string {
	peer, _ := r.Context().Value(profilePeerKey{}).(string)
	return peer
}
