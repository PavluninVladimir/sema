package api

import (
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Кэш только в памяти встроенного сервера. Не сохраняем содержимое
// корпоративного календаря в локальные события и в снимки веб-клиента.
type deskSources struct {
	meetings deskCache[calendar.Event]
	folders  deskCache[string]
}

type deskSourceKey struct {
	name, login, host, url, auth string
	port                         int
	from, to                     time.Time
}

func sourceKey(name string, c *store.MailConf) deskSourceKey {
	return deskSourceKey{name: name, login: c.Username, host: c.Host, url: c.EWSURL, auth: c.Auth, port: int(c.Port)}
}

type deskResult[T any] struct {
	items           []T
	loaded, attempt time.Time
	loading         bool
	problem         string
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
	if load != nil && !r.loading && time.Since(r.attempt) >= 5*time.Minute {
		r.loading = true
		go func() {
			items, problem := load()
			m.mu.Lock()
			defer m.mu.Unlock()
			r.loading, r.problem, r.attempt = false, problem, time.Now()
			if problem == "" {
				r.items, r.loaded = items, r.attempt
			}
		}()
	}
	return *r
}

func (m *deskCache[T]) expire() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.entries {
		r.attempt = time.Time{}
	}
}

func (s *Server) deskRefresh(req actionRequest) (string, error) {
	if !req.desk {
		return "", errUnhandled
	}
	switch req.Action {
	case "desk_refresh_exchange":
		s.deskData.meetings.expire()
	case "desk_refresh_folders":
		s.deskData.folders.expire()
	default:
		return "", errUnhandled
	}
	return req.Screen, nil
}
