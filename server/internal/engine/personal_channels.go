package engine

import (
	"context"
	"time"
)

// Both endpoints send their own changes. No network fallback when the
// approved agent is offline. Unacknowledged edits remain in the local store.
func (e *Engine) runPersonalChannels(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !e.FederationOn() {
				continue
			}
			f := e.Federation()
			for _, id := range f.PersonalChannels() {
				if ctx.Err() != nil {
					return
				}
				c, cancel := context.WithTimeout(ctx, 45*time.Second)
				_ = f.PushPersonal(c, id)
				cancel()
			}
		}
	}
}
