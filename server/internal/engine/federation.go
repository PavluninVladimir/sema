package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"time"
)

var FederationEnabled = store.Careful(store.DefFlag("agents.federation", false))

func (e *Engine) FederationOn() bool { return e.store.SettingFlag(FederationEnabled) }

func (e *Engine) Federation() *store.Federation {
	e.federationOnce.Do(func() {
		f := e.store.NewFederation()
		f.Enabled = e.FederationOn
		f.Relay = func(ctx context.Context, agent string, p store.Packet) (store.Packet, error) {
			var answer store.Packet
			raw, err := e.AskAgent(ctx, agent, "обмен", "обмен.v1", p)
			if err != nil || len(raw) > 512<<10 || store.Strict(raw, &answer, 8) != nil {
				return answer, store.ErrFederation
			}
			return answer, nil
		}
		f.Online = func(name string) bool { e.linkMu.Lock(); defer e.linkMu.Unlock(); return e.links[name] != nil }
		f.Notify = func(title string) {
			_, _ = e.Notify(&store.Notification{Source: "core", Title: title, Level: "info", Summary: "Откройте настройки агентов → Другие Сёмы"})
		}
		f.Safe = func(text string) bool { return e.secretMask(text) == "" && e.PromptClass(text) == store.ClassPlain }
		f.Models = func(name string) bool {
			return e.ModelOnThisMachine(name) && e.ModelIsTrusted(name) && e.hasProvider(name)
		}
		f.Model = func(ctx context.Context, name, query string) (string, error) {
			if !f.Models(name) {
				return "", store.ErrFederation
			}
			p := e.provider(name)
			if p == nil {
				return "", store.ErrFederation
			}
			return p.Complete(ctx, "Верни только одно целое неотрицательное число без пояснений. Данные для подсчёта:\n"+query)
		}
		f.Extra = e.federationAdapters
		// One authenticated RPC envelope. Mail has its own grants and never
		// inherits authorization from a model lease.
		f.SetModelHandler(func(ctx context.Context, peer, op string, data []byte) ([]byte, error) {
			switch op {
			case "profile.ui":
				return e.receiveProfile(ctx, peer, data)
			case fullProfileOperation:
				return e.receiveFullProfile(ctx, peer, data)
			case store.ProfileMemoryCopyOperation:
				return e.receiveProfileMemoryCopy(ctx, peer, data)
			case "profile.status":
				return e.serveProfileStatus(ctx, peer, data)
			case "mail.offer", "mail.import":
				return e.receiveGmail(ctx, peer, op, data)
			case "mail.probe", "mail.pull":
				return e.serveMailCopy(ctx, peer, op, data)
			}
			return e.handleModelControl(ctx, peer, op, data)
		})
		e.federation = f
	})
	return e.federation
}

func (e *Engine) federationAdapters() []store.Capability {
	var out []store.Capability
	add := func(kind, name, version string) {
		if name == "" {
			return
		}
		out = append(out, store.Capability{Name: kind + "." + name, Version: fmt.Sprintf("%x", sha256.Sum256([]byte(version))), Schema: "name", Fields: []string{"title"}, Effect: "read", Class: "project", Method: "describe", Limit: 1})
	}
	for _, t := range e.builtinTools() {
		add("tool", t.Name, t.Args+"|"+t.Need)
	}
	for _, m := range e.Modules() {
		b, _ := json.Marshal(m)
		add("module", m.Name, string(b))
	}
	for _, s := range e.Skills() {
		if s.Enabled {
			add("skill", s.Name, s.Text)
		}
	}
	list, _ := e.store.MCPServers()
	for _, m := range list {
		if m.Enabled {
			for _, t := range m.Tools {
				add("mcp", m.Name+"."+t, m.URL+"|"+t)
			}
		}
	}
	return out
}
func (e *Engine) federationAsk(ctx context.Context, agent string, raw json.RawMessage) (any, error) {
	if !e.FederationOn() || !e.AgentAllowed(agent, "обмен") || len(raw) > 512<<10 {
		return nil, store.ErrFederation
	}
	a, ok := e.store.Agent(agent)
	if !ok || AgentRole(a) != RoleResident {
		return nil, store.ErrFederation
	}
	var p store.Packet
	if store.Strict(raw, &p, 8) != nil {
		return nil, store.ErrFederation
	}
	return e.Federation().Receive(ctx, agent, p)
}
func (e *Engine) handleFederation(ctx context.Context, w *store.WorkItem) error {
	err := e.Federation().Run(ctx, w.Ref)
	if errors.Is(err, store.ErrFWait) {
		return postpone(time.Duration(e.QueuePauseMs()+1000)*time.Millisecond, "ожидается узел обмена")
	}
	return err
}
