package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"sync"
	"time"

	v "github.com/PavluninVladimir/sema/server/internal/vaultv3"
)

// Запрос передаётся только родителю встроенного процесса. На входе
// разрешены блокировка и ответ на один уже открытый запрос.
type vaultChannel struct {
	conn    net.Conn
	life    v.Lifecycle
	mu      sync.Mutex
	closed  bool
	pending string
	result  chan bool
	cancel  context.CancelFunc
}

func (e *Engine) AttachVaultDesk(ctx context.Context, c net.Conn) {
	d := &vaultChannel{conn: c}
	e.vaultDesk = d
	go d.listen(ctx)
}

func (d *vaultChannel) lock(closed bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if closed {
		d.closed = true
	}
	if d.cancel != nil {
		d.cancel()
	}
	if d.pending != "" {
		d.result <- false
		d.pending = ""
	}
	d.life.Lock()
}

func (d *vaultChannel) listen(ctx context.Context) {
	stop := context.AfterFunc(ctx, func() { d.conn.Close() })
	defer stop()
	defer d.conn.Close()
	defer d.lock(true)
	in := bufio.NewScanner(d.conn)
	in.Buffer(make([]byte, 128), 128)
	for in.Scan() {
		line := in.Text()
		if line == "lock" {
			d.lock(false)
			continue
		}
		d.mu.Lock()
		id := d.pending
		if id == "" || line != "allow "+id && line != "deny "+id {
			d.mu.Unlock()
			return
		}
		d.pending = ""
		d.result <- line == "allow "+id
		d.mu.Unlock()
	}
}

func (d *vaultChannel) confirm(ctx context.Context, p v.Prompt, b vaultBinding) bool {
	if p.Action != v.RestartService || p.Target != b.Host || p.Owner != b.Owner || p.Space != b.Space || p.Ref != b.Ref || p.Version != b.Version || ctx.Err() != nil {
		return false
	}
	id := rand.Text()
	msg, err := json.Marshal(map[string]string{"id": id, "action": string(p.Action), "host": b.Host, "address": b.Address, "user": b.User, "unit": b.Unit, "space": b.Space, "fingerprint": b.Fingerprint})
	if err != nil || len(msg) > 4095 {
		return false
	}
	d.mu.Lock()
	if d.closed || d.pending != "" {
		d.mu.Unlock()
		return false
	}
	result := make(chan bool, 1)
	d.pending = id
	d.result = result
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.pending == id {
			d.pending = ""
		}
		d.mu.Unlock()
	}()
	if d.conn.SetWriteDeadline(time.Now().Add(2*time.Second)) != nil {
		return false
	}
	if _, err = d.conn.Write(append(msg, '\n')); err != nil {
		d.conn.Close()
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case ok := <-result:
		return ok && ctx.Err() == nil
	}
}

// Вызов доступен только доверенному адаптеру ядра. Нет маршрута из
// HTTP, MCP или сценариев. Транспорт должен принимать отмену контекста.
func (e *Engine) runVaultDesk(ctx context.Context, s *v.Session, b vaultBinding, deliver func(context.Context, vaultBinding, []byte) bool) error {
	d := e.vaultDesk
	if d == nil || deliver == nil {
		return v.ErrInvalid
	}
	d.mu.Lock()
	if d.closed || d.cancel != nil || !d.life.Owns(s) {
		d.mu.Unlock()
		return v.ErrInvalid
	}
	request, cancel := context.WithTimeout(ctx, time.Minute)
	d.cancel = cancel
	d.mu.Unlock()
	defer func() { cancel(); d.mu.Lock(); d.cancel = nil; d.mu.Unlock() }()
	gate := vaultLocal{engine: e, binding: b, confirm: d.confirm, handoff: deliver}
	return gate.run(request, s)
}
