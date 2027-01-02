package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const memoryHistoryRPC = "память.history.v1"
const historyTicketTTL = 2 * time.Minute
const memoryHistoryWireLimit = 512 << 10

var historyAction = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64} · (выполнено|ошибка|запрошено)$`)
var errHistoryConfirm = errors.New("подтвердите импорт для этой папки в «Память → Сессии» на выбранной главной Сёме, затем повторите импорт")

var historyID = regexp.MustCompile(`^[a-zA-Z0-9._:/-]{1,128}$`)

type historyTicket struct {
	link    *link
	session store.MemoryHistorySession
	expires time.Time
}

type historyRequest struct {
	Op       string                       `json:"op"`
	Path     string                       `json:"path,omitempty"`
	Agent    string                       `json:"agent,omitempty"`
	Area     string                       `json:"area,omitempty"`
	Model    string                       `json:"model,omitempty"`
	Session  string                       `json:"session,omitempty"`
	Ticket   string                       `json:"ticket,omitempty"`
	Messages []store.MemoryHistoryMessage `json:"messages,omitempty"`
	Ended    bool                         `json:"ended,omitempty"`
}

func (e *Engine) memoryHistoryScope(ctx context.Context, device string, wire *link, req historyRequest, preflight bool) (store.MemoryHistoryScope, error) {
	denied := store.ErrMemoryHistoryAccess
	if wire == nil || wire.agent != device || wire.fingerprint == "" || e.protectedProfile() {
		return store.MemoryHistoryScope{}, denied
	}
	d, ok := e.store.Agent(device)
	if !ok || d.State != store.AgentOK || d.Fingerprint != wire.fingerprint || AgentRole(d) == RoleGateway || !slices.Contains(d.Allowed, CanMemory) {
		return store.MemoryHistoryScope{}, denied
	}
	if strings.EqualFold(req.Agent, "pi") {
		req.Agent = "pi"
	}
	if req.Agent != "Codex" && req.Agent != "pi" || len(req.Path) > 4096 || req.Path == "/" || !path.IsAbs(req.Path) ||
		path.Clean(req.Path) != req.Path || strings.ContainsAny(req.Path, "\x00\r\n") || !historyID.MatchString(req.Session) ||
		req.Model != "" && !historyID.MatchString(req.Model) {
		return store.MemoryHistoryScope{}, denied
	}
	c, ok := e.store.MemoryConsumerByPrefix(store.ConsumerMCP, req.Agent, req.Path)
	if !ok || c.Path == "/" {
		return store.MemoryHistoryScope{}, denied
	}
	for _, name := range c.Areas {
		if req.Area != "" && req.Area != name {
			continue
		}
		area, ok := e.store.MemoryArea(name)
		if !ok || area.Forget || area.Confirm == store.ConfirmNever {
			continue
		}
		scope := store.MemoryHistoryScope{Device: device, Fingerprint: wire.fingerprint, Agent: req.Agent, Path: req.Path, Area: name, Consumer: c.ID}
		allowed, err := e.store.MemoryHistoryGranted(ctx, scope)
		if err != nil {
			return store.MemoryHistoryScope{}, denied
		}
		removed, err := e.store.MemoryHistoryRemoved(ctx, scope, req.Session)
		if err != nil || removed {
			return store.MemoryHistoryScope{}, denied
		}
		if allowed {
			return scope, nil
		}
		if area.Confirm == store.ConfirmAsk && preflight {
			if err := e.store.RequestMemoryHistory(ctx, scope); err != nil {
				return store.MemoryHistoryScope{}, denied
			}
			return store.MemoryHistoryScope{}, errHistoryConfirm
		}

	}
	return store.MemoryHistoryScope{}, denied
}

func (e *Engine) historyAsk(ctx context.Context, device string, raw json.RawMessage) (any, error) {
	invalid := errors.New("неверный запрос истории")
	if len(raw) > memoryHistoryWireLimit || !utf8.Valid(raw) {
		return nil, invalid
	}
	var req historyRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	wire, _ := ctx.Value(executorLinkKey{}).(*link)
	switch req.Op {
	case "preflight":
		if req.Ticket != "" || len(req.Messages) != 0 || req.Ended {
			return nil, invalid
		}
		scope, err := e.memoryHistoryScope(ctx, device, wire, req, true)
		if err != nil {
			return nil, err
		}
		entropy := make([]byte, 24)
		if _, err := rand.Read(entropy); err != nil {
			return nil, errors.New("не удалось открыть импорт истории")
		}
		id := hex.EncodeToString(entropy)
		now := time.Now()
		ticket := historyTicket{wire, store.MemoryHistorySession{MemoryHistoryScope: scope, ExternalID: req.Session, Model: req.Model}, now.Add(historyTicketTTL)}
		e.historyMu.Lock()
		if e.historyTickets == nil {
			e.historyTickets = make(map[string]historyTicket)
		}
		for token, t := range e.historyTickets {
			if !now.Before(t.expires) {
				delete(e.historyTickets, token)
			}
		}
		if len(e.historyTickets) >= 512 {
			e.historyMu.Unlock()
			return nil, errors.New("слишком много ожидающих импортов истории")
		}
		e.historyTickets[id] = ticket
		e.historyMu.Unlock()
		return map[string]string{"ticket": id}, nil
	case "import":
		if req.Path != "" || req.Agent != "" || req.Area != "" || req.Model != "" || req.Session != "" ||
			len(req.Ticket) != 48 || len(req.Messages) > 100 {
			return nil, invalid
		}
		e.historyMu.Lock()
		ticket, ok := e.historyTickets[req.Ticket]
		ok = ok && wire != nil && ticket.link == wire && ticket.session.Device == device
		if ok {
			delete(e.historyTickets, req.Ticket)
		}
		e.historyMu.Unlock()
		if !ok || !time.Now().Before(ticket.expires) {
			return nil, store.ErrMemoryHistoryAccess
		}
		return e.importMemoryHistory(ctx, wire, ticket.session, req)
	default:
		return nil, invalid
	}
}

func (e *Engine) importMemoryHistory(ctx context.Context, wire *link, session store.MemoryHistorySession, req historyRequest) (any, error) {
	scope, err := e.memoryHistoryScope(ctx, session.Device, wire, historyRequest{
		Path: session.Path, Agent: session.Agent, Area: session.Area, Model: session.Model, Session: session.ExternalID,
	}, false)
	if err != nil || session.MemoryHistoryScope != scope {
		return nil, store.ErrMemoryHistoryAccess
	}
	messages := make([]store.MemoryHistoryMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		if !historyID.MatchString(m.ID) || m.Role != "user" && m.Role != "assistant" && m.Role != "action" || len(m.Text) > 64<<10 || strings.ContainsRune(m.Text, 0) {
			return nil, errors.New("неверное сообщение истории")
		}
		if m.Role == "action" && !historyAction.MatchString(m.Text) {
			return nil, errors.New("неверная отметка действия в истории")
		}
		if m.At != "" {
			at, err := time.Parse(time.RFC3339Nano, m.At)
			if err != nil || at.After(time.Now().Add(5*time.Minute)) {
				return nil, errors.New("неверное время сообщения истории")
			}
			m.At = at.UTC().Format(time.RFC3339Nano)
		}
		if strings.TrimSpace(m.Text) == "" || e.rejectHistoryText(m.Text) {
			continue
		}
		messages = append(messages, m)
	}
	skipped := len(req.Messages) - len(messages)
	if len(messages) == 0 && !req.Ended {
		return map[string]any{"accepted": true, "stored": 0, "skipped": skipped, "duplicates": 0}, nil
	}
	session.Ended = req.Ended
	session.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	n, err := e.store.AddMemoryHistory(ctx, session, messages)
	if err != nil {
		if errors.Is(err, store.ErrMemoryHistoryAccess) {
			return nil, err
		}
		return nil, errors.New("не удалось сохранить историю")
	}
	return map[string]any{"accepted": true, "stored": n, "skipped": skipped, "duplicates": len(messages) - n}, nil
}

func (e *Engine) rejectHistoryText(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{"<think", "<analysis", "<reasoning", "</think", "</analysis", "</reasoning", "[analysis]", "analysis channel"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	_, ownSecret := e.hasOwnValue(text)
	return ownSecret || e.secretMask(text) != ""
}
