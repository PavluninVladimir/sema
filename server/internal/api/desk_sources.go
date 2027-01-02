package api

import (
	"fmt"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Кэш только в памяти встроенного сервера. Не сохраняем содержимое
// корпоративного календаря в локальные события и в снимки веб-клиента.
type deskSources struct {
	offline              sync.Map
	syncer               deskSync
	meetings             deskCache[calendar.Event]
	materials            deskCache[meetingMaterial]
	folders              deskCache[deskFolder]
	mail                 deskMailCache
	inboxBodies          deskCache[struct{}]
	images               deskImageOffers
	rendered             letterRenderCache
	initSlots            sync.Once
	listSlots, warmSlots chan struct{}
}

type deskSourceKey struct {
	interval                     time.Duration
	name, login, host, url, auth string
	connection                   [32]byte
	port                         int
	inboxLetter                  int64
	from, to                     time.Time
}

func sourceKey(name string, c *store.MailConf) deskSourceKey {
	return deskSourceKey{name: name, login: c.Username, host: c.Host, url: c.EWSURL, auth: c.Auth, port: int(c.Port)}
}

type deskResult[T any] struct {
	items                []T
	loaded, attempt      time.Time
	loading, invalidated bool
	problem              string
}
type deskCache[T any] struct {
	mu      sync.Mutex
	entries map[deskSourceKey]*deskResult[T]
}

// Пятисекундный опрос получает готовый результат. На один ключ в каждый
// момент приходится не более одного запроса. Ограничиваем и разные периоды.
func (m *deskCache[T]) get(k deskSourceKey, load func() ([]T, string)) deskResult[T] {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[deskSourceKey]*deskResult[T])
	}
	r := m.entries[k]
	if r == nil {
		if load == nil {
			return deskResult[T]{}
		}
		if len(m.entries) >= 32 {
			var oldest *deskResult[T]
			var previous deskSourceKey
			for id, v := range m.entries {
				if !v.loading && (oldest == nil || v.attempt.Before(oldest.attempt)) {
					oldest, previous = v, id
				}
			}
			if oldest == nil {
				return deskResult[T]{problem: "Дождитесь загрузки открытых календарей и папок."}
			}
			delete(m.entries, previous)
		}
		r = &deskResult[T]{}
		m.entries[k] = r
	}
	ttl := k.interval
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if load != nil && !r.loading && time.Since(r.attempt) >= ttl {
		r.loading = true
		started := time.Now()
		go func() {
			items, problem := load()
			m.mu.Lock()
			defer m.mu.Unlock()
			r.loading, r.problem, r.attempt = false, problem, time.Now()
			if r.invalidated {
				r.attempt, r.invalidated = time.Time{}, false
				return
			}
			if problem == "" {
				r.items, r.loaded = items, r.attempt
				// The calendar timer starts alongside the initial fetch. Counting
				// from completion would skip the first scheduled refresh.
				if !k.from.IsZero() && r.loaded.Sub(started) < ttl {
					r.attempt = started
				}
			}
		}()
	}
	return *r
}

func (m *deskCache[T]) expire() { m.expireAccount("") }

func (m *deskCache[T]) expireAccount(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, r := range m.entries {
		if name == "" || key.name == name {
			r.attempt = time.Time{}
			r.invalidated = r.loading
		}
	}
}

func (s *Server) deskRefresh(req actionRequest) (string, error) {
	if req.pwa && req.owner && req.Action == "desk_transfer_meeting" {
		return s.transferMeetingProject(req)
	}
	if !req.desk && (!browserCalendarAction(req) || !allowPWACalendarAction(req.Action)) {
		return "", errUnhandled
	}
	switch req.Action {
	case "desk_mail_link", "desk_mail_unlink":
		return s.mailProjectAction(req)
	case "desk_dismiss_cancellation":
		e, _ := s.cachedAppointment(req.Target)
		if e.InviteStatus != "Cancelled" || req.Params["version"] != meetingStamp(e) {
			return "", fmt.Errorf("уведомление изменилось. Обновите календарь")
		}
		return req.Screen, s.eng.Store().SetSetting("desk.reply."+meetingStamp(e), "dismissed")
	case "desk_invitation_reply":
		return s.replyInvitation(req)
	case "desk_transfer_meeting":
		return s.transferMeetingProject(req)
	case "desk_calendar_links":
		return s.saveMeetingLinks(req)
	case "desk_calendar_shift":
		return s.submitShift(req)
	case "desk_calendar_move", "desk_calendar_color", "desk_calendar_delete":
		return s.deskChangeMeeting(req)
	case "desk_mail_signature", "desk_mail_sync":
		return s.saveDeskMailPreferences(req)
	case "desk_load_images":
		return req.Screen, s.deskData.images.start(req.Screen, req.Target)
	case "desk_refresh_mail":
		return s.deskReloadFolder(req.Screen)
	case "desk_refresh_exchange":
		s.deskData.meetings.expire()
	case "desk_refresh_folders":
		s.deskData.folders.expireAccount(req.Target)
	default:
		return "", errUnhandled
	}
	return req.Screen, nil
}
