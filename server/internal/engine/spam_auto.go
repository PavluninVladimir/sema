package engine

import (
	"fmt"
	"log"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// spamAutoAboveDef — уверенность фильтра (в процентах), с которой Сёма
// уносит письмо в спам сам, не спрашивая (ux-audit-fixes 8.5). Итог виден
// на «Почте» списком «Сёма унёс сам» с кнопкой «Не спам». 0 — всегда
// спрашивать, как до 6 декабря 2026: перенос трогает почтовый сервер, и
// включает его человек.
var spamAutoAboveDef = store.DefCount("spam.auto_above", 0, 0, 100)

// SpamAutoAboveKey — ключ порога для «Почта → Спам».
var SpamAutoAboveKey = spamAutoAboveDef.Key

// spamAutoMove — письмо, которое фильтр счёл спамом с уверенностью не ниже
// порога, переносится сразу. Счёт в письме, ящик «только читать» и неудача
// переноса оставляют решение человеку.
func (e *Engine) spamAutoMove(sess *mail.Session, messageID string, uid uint32, m *store.Message) {
	why := e.spamAutoWhy(m)
	if why == "" {
		return
	}
	if _, err := sess.MoveToJunkByID(messageID, uid); err != nil {
		log.Printf("spam auto-move uid %d: %v", uid, err)
		return // остаётся «ждёт решения»: перенос не удался
	}
	now := time.Now()
	m.Status = store.StatusAutoMoved
	m.MovedAt = &now
	if m.Reason != "" {
		why += " · " + m.Reason
	}
	m.Reason = why
}

// spamAutoWhy — переносить ли письмо самому и как это объяснить; пусто —
// решает человек. Письмо со счётом остаётся ждать с объяснением почему.
func (e *Engine) spamAutoWhy(m *store.Message) string {
	порог := e.store.SettingInt(spamAutoAboveDef)
	if порог <= 0 || m.Status != store.StatusPending || m.Confidence*100 < float64(порог) {
		return ""
	}
	if e.MailboxReadOnly(m.Account) {
		return ""
	}
	why := fmt.Sprintf("Сёма решил сам: уверенность %.0f %% не ниже порога %d %%", m.Confidence*100, порог)
	if e.holdForMoney(m, why) {
		return ""
	}
	return why
}
