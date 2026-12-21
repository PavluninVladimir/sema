package api

import (
	"context"
	"sync"
	"time"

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
	defer w.stop()
	name := w.key.name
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
	start := func() {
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
	// Список папок прогревает входящие, сам по себе наблюдатель писем не меняет.
	refresh := func() {
		s.deskData.folders.expireAccount(name)
		s.deskData.mail.expirePages(w.key)
		s.deskData.folders.get(w.key, func() ([]deskFolder, string) { return s.readDeskFolders(w.key, true) })
	}
	s.deskData.folders.get(w.key, func() ([]deskFolder, string) { return s.readDeskFolders(w.key, true) })
	for {
		select {
		case <-ctx.Done():
			return
		case <-lease.C:
			d.mu.Lock()
			stale := time.Since(d.last) > 2*time.Minute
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
			refresh()
			s.warmMeetings(w.key)
		case <-ready:
			state("В реальном времени")
		case err := <-ended:
			select {
			case <-ready:
			default:
			}
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				retry = time.After(time.Second)
			} else {
				state("Мгновенное обновление недоступно · Проверка по расписанию")
				retry = time.After(max(5*time.Minute, w.key.interval))
			}
		case <-retry:
			retry = nil
			start()
		}
	}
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
