package engine

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	v "github.com/PavluninVladimir/sema/server/internal/vaultv3"
)

// Адрес, учётная запись, служба и отпечаток фиксируются владельцем.
// Полномочие нельзя получить через схему действий, MCP или модуль.
type vaultBinding struct {
	Host, Address, User, Fingerprint, Unit, Space, Owner, Ref string
	Version                                                   uint64
}
type vaultLocal struct {
	engine  *Engine
	binding vaultBinding
	ctx     context.Context
	confirm func(context.Context, v.Prompt, vaultBinding) bool
	handoff func(context.Context, vaultBinding, []byte) bool
}

func validUnit(s string) bool {
	if len(s) == 0 || len(s) > 100 || s[0] == '-' || !strings.HasSuffix(s, ".service") {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.", r) {
			return false
		}
	}
	return true
}
func (g *vaultLocal) Check(p v.Prompt) v.Rights {
	b := g.binding
	if g.ctx.Err() != nil || p.Space != b.Space || p.Owner != b.Owner || p.Action != v.RestartService || p.Ref != b.Ref || p.Version != b.Version || p.Target != b.Host || !validUnit(b.Unit) || b.Fingerprint == "" {
		return v.Rights{}
	}
	h, ok := g.engine.store.Host(b.Host)
	if !ok || h.NoSudo || h.Kind != store.HostLinux || h.Paused != "" || h.NewFP != "" || h.Fingerprint != b.Fingerprint || h.User != b.User || net.JoinHostPort(h.Addr, strconv.Itoa(h.Port)) != b.Address {
		return v.Rights{}
	}
	ruling := g.engine.Decide(b.Host, "systemctl --user restart "+b.Unit)
	if ruling.Policy != PolicyAllow && ruling.Policy != PolicyAsk || !ruling.CanAllow() {
		return v.Rights{}
	}
	return v.Rights{LocalOwner: true, SSH: true, Use: true}
}
func (g *vaultLocal) Confirm(p v.Prompt) bool {
	return g.confirm != nil && g.confirm(g.ctx, p, g.binding)
}
func (g *vaultLocal) Deliver(p v.Prompt, value []byte) bool {
	if g.handoff == nil || !g.Check(p).Use {
		return false
	}
	return g.handoff(g.ctx, g.binding, value)
}
func (g *vaultLocal) Audit(action v.Action, ok bool) {
	g.engine.store.LogSecret(store.SecretUse{Name: "vault-v3", Who: "Сёма на Mac", Granted: ok, Note: string(action)})
}

// Только доверенный локальный адаптер. Сетевой транспорт не получает ни
// произвольную команду, ни возможность повторить запрос автоматически.
func (g *vaultLocal) run(parent context.Context, s *v.Session) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	local := *g
	local.ctx = ctx
	b, e := v.NewBroker(s, g.binding.Owner, &local)
	if e != nil {
		return e
	}
	return b.RunContext(ctx, v.Request{Action: v.RestartService, Target: g.binding.Host, Ref: g.binding.Ref})
}

// Фоновому процессу доступна только проверка наличия актуальной копии.
// Доступ к расшифрованным данным и подтверждению здесь отсутствует.
type vaultBackupStatus interface {
	Backup() ([]byte, v.Receipt, error)
}

func vaultBackgroundCheck(a vaultBackupStatus) bool {
	_, _, e := a.Backup()
	return e == nil
}
