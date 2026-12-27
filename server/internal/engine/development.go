package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

var DevelopmentEnabled = store.Careful(store.DefFlag("agents.development_enabled", false))

func (e *Engine) DevelopmentOn() bool { return e.store.SettingFlag(DevelopmentEnabled) }

type DevelopmentRule = store.DevelopmentRule

type developmentEvent struct {
	Event   string `json:"event"`
	Path    string `json:"path"`
	Client  string `json:"client"`
	Peer    string `json:"peer"`
	Stage   string `json:"stage"`
	Expires int64  `json:"expires"`
	Text    string `json:"text"`
}

func strictDevelopmentJSON(raw []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

// Допуск agent-link и право памяти уже проверены в handleAgentAsk.
// Для передачи между узлами нужны ещё правила конкретной пары и проекта.
func (e *Engine) developmentNote(agent string, raw json.RawMessage) (any, error) {
	denied := errors.New("обмен заметками для проекта не разрешён")
	if e.protectedProfile() || !e.DevelopmentOn() {
		return nil, denied
	}
	var v developmentEvent
	if len(raw) > 256<<10 || !strictDevelopmentJSON(raw, &v) {
		return nil, denied
	}
	id, err := hex.DecodeString(v.Event)
	peer, perr := hex.DecodeString(v.Peer)
	now := time.Now().Unix()
	if err != nil || len(id) != 16 || perr != nil || len(peer) != 32 || v.Event != strings.ToLower(v.Event) || v.Expires <= now || v.Expires > now+86460 || v.Client == "" || v.Path == "" || len(v.Text) > 32768 {
		return nil, denied
	}
	rules, err := e.DevelopmentRules()
	if err != nil {
		return nil, denied
	}
	var rule *DevelopmentRule
	for i, r := range rules {
		if r.Agent == agent && r.Client == v.Client && r.Path == v.Path && r.Peer == v.Peer {
			if rule != nil {
				return nil, denied
			}
			rule = &rules[i]
		}
	}
	a, ok := e.store.Agent(agent)
	if rule == nil || !ok || AgentRole(a) != RoleResident || a.Fingerprint == "" || rule.Fingerprint != a.Fingerprint {
		return nil, denied
	}
	switch v.Stage {
	case "process", "check-process":
		if !rule.Process {
			return nil, denied
		}
	case "result", "check-result":
		if !rule.Import {
			return nil, denied
		}
	default:
		return nil, denied
	}
	o := e.ExternalOrigin(v.Client, v.Path)
	if len(o.Consumer.Areas) == 0 || o.Consumer.Path != v.Path {
		return nil, denied
	}
	reply := map[string]any{"event": v.Event, "stage": v.Stage}
	if strings.HasPrefix(v.Stage, "check-") {
		return reply, nil
	}
	text := strings.TrimSpace(dropSecretLines(v.Text, e))
	if v.Stage == "result" && text != "" {
		text = "[импорт " + v.Peer[:12] + "] " + text
	}
	body, _ := json.Marshal(v)
	digest := fmt.Sprintf("%x", sha256.Sum256(append([]byte(agent+"\x00"), body...)))
	sid, err := e.store.ApplyDevelopmentNote(v.Event, digest, v.Expires, o.Consumer.ID, o.Agent, text, summaryKeep)
	if err != nil {
		return nil, err
	}
	if sid != 0 {
		if s, err := e.store.MemorySession(sid); err == nil && len([]rune(s.Summary)) >= e.SummaryFoldAt() {
			_ = e.store.Enqueue(WorkSessionFold, strconv.FormatInt(sid, 10), "", 4)
		}
	}
	if v.Stage == "process" && rule.Export && text != "" {
		if e.protectedProfile() {
			return reply, nil
		}
		for _, area := range o.Consumer.Areas {
			a, ok := e.store.MemoryArea(area)
			if !ok || !a.Outbound {
				return reply, nil
			}
		}
		reply["result"] = text
	}
	return reply, nil
}

func (e *Engine) DevelopmentRules() ([]DevelopmentRule, error) { return e.store.DevelopmentRules() }

func (e *Engine) ChangeDevelopmentRule(add *DevelopmentRule, remove string) error {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	if add == nil {
		return e.store.DeleteDevelopmentRule(remove)
	}
	peer, err := hex.DecodeString(add.Peer)
	if err != nil || len(peer) != 32 || add.Peer != strings.ToLower(add.Peer) || add.Agent == "" || add.Client == "" || add.Path == "" ||
		(!add.Process && !add.Import) || add.Export && !add.Process {
		return errors.New("проверьте проект, отпечаток и разрешённые действия")
	}
	a, ok := e.store.Agent(add.Agent)
	if !ok || AgentRole(a) != RoleResident || a.Fingerprint == "" || !e.AgentAllowed(add.Agent, CanMemory) {
		return errors.New("сначала разрешите агенту работу с памятью")
	}
	c, ok := e.store.MemoryConsumerByPrefix(store.ConsumerMCP, add.Client, add.Path)
	if !ok || c.Path != add.Path || len(c.Areas) == 0 {
		return errors.New("сначала выдайте области памяти клиенту для этой папки")
	}
	r := *add
	r.Fingerprint = a.Fingerprint
	return e.store.AddDevelopmentRule(r)
}
