package api

import (
	"context"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// The open screen polls normally while the selected letter is loading.
// Keep in-flight requests and retries separate from live folder pages.
func (s *Server) loadDeskInboxBody(m store.Message, cfg *store.MailConf) deskResult[struct{}] {
	const unavailable = "Не удалось загрузить текст письма из ящика."
	if cfg == nil || m.UID == 0 || s.eng.RequireMailSource(m.Account) != nil {
		return deskResult[struct{}]{problem: unavailable}
	}
	connection := deskMailboxKey(m.Account, cfg)
	key := connection
	key.inboxLetter = m.ID
	key.interval = 0 // failed reads back off for the cache's default five minutes
	return s.deskData.inboxBodies.get(key, func() ([]struct{}, string) {
		st := s.eng.Store()
		id := []int64{m.ID}
		bodies, err := st.Bodies(id)
		if err != nil {
			return nil, unavailable
		}
		if _, ok := bodies[m.ID]; ok {
			return nil, ""
		}
		active := func() bool {
			current := s.eng.DeskMailConfig(m.Account)
			return current != nil && deskMailboxKey(m.Account, current) == connection && s.eng.RequireMailSource(m.Account) == nil
		}
		if !active() {
			return nil, unavailable
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		body, err := s.eng.DeskInboxBody(ctx, m)
		if err != nil || !active() || strings.TrimSpace(body.Text+body.HTML) == "" {
			return nil, unavailable
		}
		bodies, err = st.Bodies(id)
		if err != nil {
			return nil, unavailable
		}
		if _, ok := bodies[m.ID]; !ok {
			if err := st.SaveBody(m.ID, body); err != nil {
				return nil, unavailable
			}
		}
		return nil, ""
	})
}
