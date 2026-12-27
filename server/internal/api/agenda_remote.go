package api

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) sendRemoteBlock(ctx context.Context, w store.AgendaWork) error {
	return s.eng.Federation().SendBusy(ctx, w)
}
