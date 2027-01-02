package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type ModelControlInfo struct {
	Conflict           bool
	Mode, Peer, Notice string
	Keys               bool
	Preview            []string
	Peers              []store.ModelPeer
}
type modelLease struct {
	Preview                            []string
	SkipSync                           bool
	Accepted                           string
	Mode, Peer, Session, Local, Remote string
	Until                              int64
	Keys                               bool
}
type modelController struct {
	once    sync.Once
	state   atomic.Pointer[modelLease]
	mu      sync.RWMutex
	notice  atomic.Pointer[string]
	request func(context.Context, string, string, []byte) ([]byte, error)
}

var errModelOffline = errors.New("Нет ответа через агента. Проверьте подключение и разрешение «Обмен»")
var errModelConflict = errors.New("Настройки изменились с обеих сторон. Автоматическая замена остановлена")
var errModelState = errors.New("Состояние управления изменилось. Обновите экран и проверьте разрешение на сервере")

func (e *Engine) lease() modelLease {
	c := &e.modelControl
	c.once.Do(func() {
		l := modelLease{Mode: "local"}
		if e.store != nil {
			raw, err := e.store.LoadModelControl()
			if err != nil || len(raw) > 0 && json.Unmarshal(raw, &l) != nil {
				l = modelLease{Mode: "blocked"}
			}
		}
		c.state.Store(&l)
	})
	return *c.state.Load()
}
func (e *Engine) saveLease(l modelLease) error {
	raw, err := json.Marshal(l)
	if err != nil || e.store.SaveModelControl(raw) != nil {
		return errors.New("Не удалось сохранить состояние управления моделями")
	}
	e.modelControl.state.Store(&l)
	return nil
}
func (e *Engine) modelRemote() bool {
	if e == nil {
		return false
	}
	switch e.lease().Mode {
	case "local", "grant", "host", "preview":
		return false
	}
	return true
}
func (e *Engine) ModelControl() ModelControlInfo {
	l := e.lease()
	i := ModelControlInfo{Mode: l.Mode, Peer: l.Peer, Keys: l.Keys, Peers: e.Federation().ModelPeers()}
	if p := e.modelControl.notice.Load(); p != nil {
		i.Notice = *p
		i.Conflict = i.Notice == errModelConflict.Error()
	}
	if l.Mode == "preview" {
		data, err := e.ExportModelSettings(false)
		i.Preview = append([]string(nil), l.Preview...)
		if err != nil || digestModels(data) != l.Local {
			i.Notice = "Настройки изменены. Повторите проверку"
		}
	}
	if (l.Mode == "grant" || l.Mode == "preview") && l.Until <= time.Now().Unix() {
		i.Notice = "Срок разрешения истёк. Отмените передачу и повторите подключение"
	}
	if l.Mode == "blocked" {
		i.Notice = "Не удалось прочитать состояние управления. Вызовы приостановлены"
	}
	return i
}

type controlPacket struct {
	SkipSync                bool
	Binding                 string
	Preview                 []string
	Session, Revision, Code string
	Keys                    bool
	Until                   int64
	Data                    json.RawMessage `json:",omitempty"`
}

func digestModels(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func (e *Engine) contact(ctx context.Context, l modelLease, op string, p controlPacket) (controlPacket, error) {
	var answer controlPacket
	p.Session = l.Session
	raw, err := json.Marshal(p)
	if err != nil {
		return answer, errModelState
	}
	request := e.modelControl.request
	if request == nil {
		request = e.Federation().ModelRequest
	}
	raw, err = request(ctx, l.Peer, op, raw)
	if err != nil || json.Unmarshal(raw, &answer) != nil {
		return answer, errModelOffline
	}
	switch answer.Code {
	case "ok":
		return answer, nil
	case "conflict":
		return answer, errModelConflict
	case "binding":
		return answer, errors.New("Адрес или идентификатор модели на сервере отличается. Проверьте подключение")
	case "settings":
		return answer, errors.New("Сервер отклонил настройки. Проверьте модели, адреса и ключи")
	}
	return answer, errModelState
}
func (e *Engine) invocationBinding(data []byte) string {
	var req modelInvocation
	if json.Unmarshal(data, &req) != nil {
		return ""
	}
	if req.Kind == "embed" {
		return e.ModelInvocationBinding("embed")
	}
	if req.Model == "embed" {
		return ""
	}
	return e.ModelInvocationBinding(req.Model)
}
func (e *Engine) modelRPC(ctx context.Context, op string, data []byte) ([]byte, error) {
	if op != "invoke" || e.lease().Mode != "remote" {
		return nil, errModelState
	}
	if err := e.ChangeModelControl(ctx, "sync", ""); err != nil {
		return nil, err
	}
	c := &e.modelControl
	c.mu.RLock()
	defer c.mu.RUnlock()
	l := e.lease()
	if l.Mode != "remote" {
		return nil, errModelState
	}
	binding := e.invocationBinding(data)
	if binding == "" {
		return nil, errors.New("Локальная или неподключённая модель недоступна на сервере")
	}
	a, err := e.contact(ctx, l, op, controlPacket{Data: data, Revision: l.Remote, Binding: binding})
	return a.Data, err
}
func (e *Engine) runModelSync(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if e.lease().Mode == "remote" {
				call, cancel := context.WithTimeout(ctx, 20*time.Second)
				_ = e.ChangeModelControl(call, "sync", "")
				cancel()
			}
		}
	}
}

func (e *Engine) handleModelControl(ctx context.Context, peer, op string, raw []byte) ([]byte, error) {
	var p controlPacket
	if peer == "" || json.Unmarshal(raw, &p) != nil {
		return nil, errModelState
	}
	c := &e.modelControl
	// Two simultaneous outgoing requests must never wait on one another.
	if op == "invoke" {
		if !c.mu.TryRLock() {
			return nil, errModelState
		}
		defer c.mu.RUnlock()
	} else {
		if !c.mu.TryLock() {
			return nil, errModelState
		}
		defer c.mu.Unlock()
	}
	l := e.lease()
	reply := func(a controlPacket) ([]byte, error) {
		if a.Code == "" {
			a.Code = "ok"
		}
		return json.Marshal(a)
	}
	denied := controlPacket{Code: "denied"}
	conflict := controlPacket{Code: "conflict"}
	if peer != l.Peer || l.Session == "" {
		return reply(denied)
	}
	grant := l.Mode == "grant" && l.Until > time.Now().Unix()
	if op == "probe" && grant {
		data, err := e.ExportModelSettings(false)
		if err != nil {
			return nil, err
		}
		return reply(controlPacket{Session: l.Session, Until: l.Until, Keys: l.Keys, Revision: digestModels(data)})
	}
	if p.Session != l.Session {
		return reply(denied)
	}
	if op == "preview" && grant {
		lines, err := e.PreviewModelSettings(p.Data)
		if err != nil {
			return reply(controlPacket{Code: "settings"})
		}
		return reply(controlPacket{Preview: lines})
	}
	if op == "release" && (l.Mode == "local" || (l.Mode == "host" && p.SkipSync)) {
		if l.Mode == "host" {
			if err := e.saveLease(modelLease{Mode: "local", Peer: peer, Session: l.Session}); err != nil {
				return nil, err
			}
		}
		return reply(controlPacket{})
	}
	if op == "status" && l.Mode == "grant" {
		// Disarm a delayed claim before telling the client it is safe to resume.
		if err := e.saveLease(modelLease{Mode: "local", Peer: peer, Session: l.Session}); err != nil {
			return nil, err
		}
		return reply(controlPacket{Code: "cancelled"})
	}
	if op == "status" && l.Mode == "local" {
		return reply(controlPacket{Code: "cancelled"})
	}
	if l.Mode != "host" && !(grant && op == "claim" && (!p.Keys || l.Keys)) {
		return reply(denied)
	}
	if op == "status" {
		return reply(controlPacket{Revision: l.Remote})
	}
	data, err := e.ExportModelSettings(false)
	if err != nil {
		return nil, err
	}
	rev := digestModels(data)
	if op == "sync" && l.Accepted == digestModels(p.Data) && rev == l.Remote {
		return reply(controlPacket{Revision: rev})
	}
	if p.Revision != rev {
		if op == "pull" {
			if err = e.RememberModelSettingsBaseline(data); err != nil {
				return nil, err
			}
			return reply(controlPacket{Revision: rev, Data: data})
		}
		return reply(conflict)
	}
	switch op {
	case "invoke":
		if p.Binding == "" || p.Binding != e.invocationBinding(p.Data) {
			return reply(controlPacket{Code: "binding"})
		}
		answer, err := e.serveModelInvocation(ctx, p.Data)
		if err != nil {
			return nil, err
		}
		return reply(controlPacket{Data: answer})
	case "pull":
		return reply(controlPacket{Revision: rev})
	case "sync", "claim":
		if op == "claim" && l.Mode != "grant" {
			return reply(denied)
		}
		if op == "claim" {
			if err = e.ResetModelSettingsBaseline(); err != nil {
				return nil, err
			}
		}
		if err = e.ApplyModelSettings(p.Data, op == "claim" && p.Keys && l.Keys); err != nil {
			return reply(controlPacket{Code: "settings"})
		}
		data, err = e.ExportModelSettings(false)
		if err != nil {
			return nil, err
		}
		rev = digestModels(data)
		if err = e.RememberModelSettingsBaseline(data); err != nil {
			return nil, err
		}
		accepted := ""
		if op == "sync" {
			accepted = digestModels(p.Data)
		}
		if err = e.saveLease(modelLease{Mode: "host", Peer: peer, Session: l.Session, Remote: rev, Accepted: accepted}); err != nil {
			return nil, err
		}
		return reply(controlPacket{Revision: rev})
	case "release":
		if err = e.saveLease(modelLease{Mode: "local", Peer: peer, Session: l.Session}); err != nil {
			return nil, err
		}
		return reply(controlPacket{})
	}
	return reply(denied)
}

func (e *Engine) ChangeModelControl(ctx context.Context, action, peer string) (err error) {
	c := &e.modelControl
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		var note *string
		if err != nil {
			msg := err.Error()
			note = &msg
		}
		c.notice.Store(note)
	}()
	l := e.lease()
	if l.Mode != "local" && peer != "" && peer != l.Peer {
		return errModelState
	}
	if action == "cancel" && (l.Mode == "grant" || l.Mode == "preview") {
		return e.saveLease(modelLease{Mode: "local", Peer: l.Peer, Session: l.Session})
	}
	if action == "grant" || action == "grant_keys" || action == "preview" {
		if l.Mode != "local" || peer == "" {
			return errModelState
		}
		if c.request == nil {
			connected := false
			for _, p := range e.Federation().ModelPeers() {
				if p.ID == peer && p.Online {
					connected = true
				}
			}
			if !connected {
				return errModelOffline
			}
		}
		if action != "preview" {
			return e.saveLease(modelLease{Mode: "grant", Peer: peer, Keys: action == "grant_keys", Session: rand.Text(), Until: time.Now().Add(10 * time.Minute).Unix()})
		}
		a, err := e.contact(ctx, modelLease{Peer: peer}, "probe", controlPacket{})
		if err != nil {
			return err
		}
		if a.Session == "" || a.Until <= time.Now().Unix() {
			return errModelState
		}
		data, err := e.ExportModelSettings(false)
		if err != nil {
			return err
		}
		preview, err := e.contact(ctx, modelLease{Peer: peer, Session: a.Session}, "preview", controlPacket{Data: data})
		if err != nil {
			return err
		}
		return e.saveLease(modelLease{Mode: "preview", Preview: preview.Preview, Peer: peer, Keys: a.Keys, Until: a.Until, Session: a.Session, Local: digestModels(data), Remote: a.Revision})
	}
	if action == "retry" && l.Mode == "pending" {
		a, err := e.contact(ctx, l, "status", controlPacket{})
		if a.Code == "cancelled" {
			return e.saveLease(modelLease{Mode: "local"})
		}
		if err != nil {
			return err
		}
		l.Mode = "remote"
		l.Preview = nil
		l.Remote = a.Revision
		if data, x := e.ExportModelSettings(false); x == nil && digestModels(data) == l.Local {
			if err = e.RememberModelSettingsBaseline(data); err != nil {
				return err
			}
		}
		return e.saveLease(l)
	}
	if action == "claim" || action == "claim_keys" {
		keys := action == "claim_keys"
		if l.Mode != "preview" || l.Until <= time.Now().Unix() || keys && !l.Keys {
			return errModelState
		}
		data, err := e.ExportModelSettings(false)
		if err != nil {
			return err
		}
		if digestModels(data) != l.Local {
			return errModelConflict
		}
		payload := data
		if keys {
			// A grant may have been withdrawn after preview. Re-check the
			// authenticated receiver before reading any transferable keys.
			grant, probeErr := e.contact(ctx, l, "probe", controlPacket{})
			if probeErr != nil {
				return probeErr
			}
			if grant.Session != l.Session || !grant.Keys || grant.Until <= time.Now().Unix() {
				return errModelState
			}
			if grant.Revision != l.Remote {
				return errModelConflict
			}
			payload, err = e.ExportModelSettings(true)
			if err != nil {
				return err
			}
			current, err := e.ExportModelSettings(false)
			if err != nil || digestModels(current) != l.Local {
				return errModelConflict
			}
		}
		l.Mode = "pending"
		if err = e.saveLease(l); err != nil {
			return err
		}
		a, err := e.contact(ctx, l, "claim", controlPacket{Revision: l.Remote, Data: payload, Keys: keys})
		if err != nil {
			if a.Code == "conflict" || a.Code == "settings" || a.Code == "denied" {
				l.Mode = "preview"
				if saveErr := e.saveLease(l); saveErr != nil {
					return saveErr
				}
			}
			return err
		}
		l.Mode = "remote"
		l.Preview = nil
		l.Remote = a.Revision
		if err = e.saveLease(l); err != nil {
			return err
		}
		return e.RememberModelSettingsBaseline(data)
	}
	if action == "release_conflict" && l.Mode == "remote" {
		note := c.notice.Load()
		if note == nil || *note != errModelConflict.Error() {
			return errModelState
		}
		l.Mode = "returning"
		l.SkipSync = true
		if err = e.saveLease(l); err != nil {
			return err
		}
	} else if (action == "sync" || action == "return") && l.Mode == "remote" {
		data, err := e.ExportModelSettings(false)
		if err != nil {
			return err
		}
		op := "pull"
		packet := controlPacket{Revision: l.Remote}
		if digestModels(data) != l.Local {
			op = "sync"
			packet.Data = data
		}
		a, err := e.contact(ctx, l, op, packet)
		if err != nil {
			return err
		}
		if op == "pull" && len(a.Data) > 0 {
			current, err := e.ExportModelSettings(false)
			if err != nil || digestModels(current) != l.Local {
				return errModelConflict
			}
			if err = e.ApplyModelSettings(a.Data, false); err != nil {
				return err
			}
			data, err = e.ExportModelSettings(false)
			if err != nil {
				return err
			}
		}
		if op == "sync" || len(a.Data) > 0 {
			l.Local = digestModels(data)
			l.Remote = a.Revision
			if err = e.RememberModelSettingsBaseline(data); err != nil {
				return err
			}
			if err = e.saveLease(l); err != nil {
				return err
			}
		}
		if action == "sync" {
			return nil
		}
		l.Mode = "returning"
		if err = e.saveLease(l); err != nil {
			return err
		}
	} else if action != "retry" || l.Mode != "returning" {
		return errModelState
	}
	a, err := e.contact(ctx, l, "release", controlPacket{Revision: l.Remote, SkipSync: l.SkipSync})
	if err != nil {
		if a.Code == "conflict" {
			l.Mode = "remote"
			if saveErr := e.saveLease(l); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	return e.saveLease(modelLease{Mode: "local"})
}
