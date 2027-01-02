package engine

import (
	"log"
	"time"
)

func (e *Engine) personalVaultReminderPass(now time.Time) int {
	// The ordinary retry pass delivers these new notifications along with
	// previous ones, respecting each channel's thresholds and quiet hours.
	queued, err := e.store.QueuePersonalVaultReminders(now)
	if err != nil {
		log.Print("хранилище: не удалось проверить сроки замены")
	}
	return len(queued)
}
