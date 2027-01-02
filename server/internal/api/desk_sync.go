package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type deskWatch struct {
	key   deskSourceKey
	timer bool
	stop  context.CancelFunc
	state string
}
type deskSync struct {
	parent context.Context
	mu     sync.Mutex
	boxes  map[string]*deskWatch
	last   time.Time
}

func (d *deskSync) status(name string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w := d.boxes[name]; w != nil {
		return w.state
	}
	return "Подключение…"
}

// Один наблюдатель на подключение. Запускаем только для живого Desk
// владельца, не при индексации экранов и не для фоновых запросов веба.
func (s *Server) watchDeskBoxes(configs map[string]*store.MailConf) {
	d := &s.deskData.syncer
	if d.parent == nil || d.parent.Err() != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = time.Now()
	if d.boxes == nil {
		d.boxes = make(map[string]*deskWatch)
	}
	for name, w := range d.boxes {
		c := configs[name]
		if c == nil || w.key != deskMailboxKey(name, c) || w.timer != (c.SyncMode == "timer") {
			w.stop()
			delete(d.boxes, name)
		}
	}
	for name, c := range configs {
		if d.boxes[name] != nil || c.LoginRefused != "" || c.Username == "" || (c.Password == "" && c.Auth != store.AuthGoogle) {
			continue
		}
		ctx, stop := context.WithCancel(d.parent)
		w := &deskWatch{key: deskMailboxKey(name, c), timer: c.SyncMode == "timer", stop: stop, state: "Подключение…"}
		if w.timer {
			w.state = "По расписанию"
		}
		d.boxes[name] = w
		go s.watchDeskBox(ctx, w)
	}
}
func (s *Server) watchDeskBox(ctx context.Context, w *deskWatch) {
	d := &s.deskData.syncer
	name := w.key.name
	defer func() {
		w.stop()
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.boxes[name] == w {
			delete(d.boxes, name)
		}
	}()
	notify := make(chan struct{}, 1)
	ready := make(chan struct{}, 1)
	ended := make(chan error, 1)
	trigger := func() {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	state := func(label string) { d.mu.Lock(); w.state = label; d.mu.Unlock() }
	var started time.Time
	mailAllowed := func() bool { return s.eng.RequireMailSource(name) == nil }
	start := func() {
		if !mailAllowed() {
			return
		}
		started = time.Now()
		go func() {
			ended <- s.eng.WatchDeskMail(ctx, name, func() {
				select {
				case ready <- struct{}{}:
				default:
				}
			}, trigger)
		}()
	}
	if !w.timer {
		start()
	}
	s.warmMeetings(w.key)
	check := time.NewTicker(w.key.interval)
	defer check.Stop()
	lease := time.NewTicker(30 * time.Second)
	defer lease.Stop()
	var retry, burst <-chan time.Time
	var backoff time.Duration
	var connected, reconnecting, reading bool
	reading = mailAllowed()
	if !reading {
		state("Почту загружает другое устройство")
	}
	// Список папок прогревает входящие, сам по себе наблюдатель писем не меняет.
	refresh := func() {
		if !mailAllowed() {
			return
		}
		s.deskData.folders.expireAccount(name)
		s.deskData.mail.expirePages(w.key)
		s.deskData.folders.get(w.key, func() ([]deskFolder, string) { return s.readDeskFolders(w.key, true) })
	}
	if reading {
		s.deskData.folders.get(w.key, func() ([]deskFolder, string) { return s.readDeskFolders(w.key, true) })
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-lease.C:
			d.mu.Lock()
			// Встроенный сервер завершается вместе с Desk. Открытый диалог
			// приостанавливает опрос экрана, но не подписку на письма.
			stale := !auth.DeskOn() && time.Since(d.last) > 2*time.Minute
			if stale && d.boxes[name] == w {
				delete(d.boxes, name)
			}
			d.mu.Unlock()
			if stale {
				return
			}
		case <-notify:
			if burst == nil {
				burst = time.After(500 * time.Millisecond)
			}
		case <-burst:
			burst = nil
			refresh()
		case <-check.C:
			// Подписка охватывает только входящие. Календарь обновляется отдельно.
			if mailAllowed() {
				if !reading && !w.timer {
					start()
				}
				if !connected {
					refresh()
				}
				reading = true
			} else {
				reading, connected, retry = false, false, nil
				state("Почту загружает другое устройство")
			}
			s.warmMeetings(w.key)
		case <-ready:
			connected = true
			state("В реальном времени")
			if reconnecting {
				// На разрыве уведомления могли потеряться.
				reconnecting = false
				trigger()
			}
		case err := <-ended:
			if errors.Is(err, engine.ErrSourceAssignedElsewhere) {
				reading, connected, retry = false, false, nil
				state("Почту загружает другое устройство")
				continue
			}
			select {
			case <-ready:
			default:
			}
			if ctx.Err() != nil {
				return
			}
			reconnecting, connected = true, false
			backoff = deskRetryDelay(backoff, err == nil || time.Since(started) >= time.Minute)
			if err == nil {
				state("Переподключение…")
			} else {
				state("Восстанавливаем соединение · Пока проверяем почту по расписанию")
			}
			retry = time.After(backoff)
		case <-retry:
			retry = nil
			start()
		}
	}
}

// Не ждём интервала почты после обрыва. Для ящиков без подписки и при
// повторяющихся отказах ограничиваем частоту повторных подключений.
func deskRetryDelay(previous time.Duration, renewed bool) time.Duration {
	if renewed || previous == 0 {
		return time.Second
	}
	return min(2*previous, 5*time.Minute)
}

func (c *deskMailCache) expirePages(key deskSourceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, r := range c.items {
		if k.source == key && k.uid == 0 {
			r.next = time.Time{}
			r.changed = r.ready != nil
		}
	}
}
