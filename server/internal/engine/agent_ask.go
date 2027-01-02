package engine

// Обратная сторона провода: не Сёма спрашивает агента, а агент Сёму.
// Раньше память жила за сетевой ручкой с токеном, и мостик рвался при
// каждом обновлении Сёмы, потому что сессия клиента жила в памяти
// контейнера. Агент стоит под launchd, переживает выкаты и уже
// держит провод — значит дверью в память должен быть он.
//
// Что можно спрашивать, решает человек: способность «память» появляется
// выключенной, как «код». Что именно будет видно — решают области,
// выданные паре «агент плюс рабочая папка» на экране «Память»: агент
// один, а проектов много, и разделение по папкам остаётся прежним.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/version"
)

// CanMemory — способность спрашивать память. Имя то же, что человек видит
// на экране «Агенты».
const CanMemory = "память"

// CanSelf — вопросы о самой Сёме. Это не способность агента и тумблера у
// неё нет: отвечать «как тебя открыть» знакомому агенту безопасно, а
// адрес и без того стоит в адресной строке.
const CanSelf = "сёма"

// agentAskTimeout — сколько Сёма отвечает агенту. Память ходит к модели за
// эмбеддингом, поэтому срок не секундный, но и не бесконечный: агент
// машины ждёт ответа, а за ним ждёт человек.
const agentAskTimeout = 2 * time.Minute

// answerAgent — ответ на запрос агента. Ошибка возвращается кадром, а не
// разрывом: соединение общее, и ронять его из-за одного отказа нельзя.
func (l *link) answerAgent(parent context.Context, e *Engine, name string, id int, method string, params json.RawMessage) {
	ctx, cancel := context.WithTimeout(parent, agentAskTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, executorLinkKey{}, l)
	res, err := e.handleAgentAsk(ctx, name, method, params)
	if ctx.Err() != nil {
		return
	}
	if err == nil && agentReplyContainsProfile(method) && e.protectedProfile() {
		err = errAgentProfileData
	}
	// As with ping, a successful heartbeat is not a user operation.
	status, managed := res.(store.ExecutorStatus)
	if method != CanExecutor+".managed.v1" || err != nil || !managed || status.Run || status.ID != 0 && status.Goal != "" {
		e.store.LogAgent(store.AgentUse{Agent: name, What: "←" + method, OK: err == nil, Detail: errText(err)})
	}
	frame := map[string]any{"jsonrpc": "2.0", "id": id}
	if err != nil {
		frame["error"] = map[string]any{"code": -32000, "message": err.Error()}
	} else {
		frame["result"] = res
	}
	body, merr := json.Marshal(frame)
	if merr != nil {
		return
	}
	_ = l.write(body)
}

// handleAgentAsk — что Сёма умеет отвечать агенту. Список закрытый:
// свой адрес, память, уведомления и потоки шлюза. Неизвестное имя —
// отказ, а не молчание.
func (e *Engine) handleAgentAsk(ctx context.Context, agent, method string, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if agentReplyContainsProfile(method) && e.protectedProfile() {
		return nil, errAgentProfileData
	}
	can, _, ok := strings.Cut(method, ".")
	if method == "обмен.приглашение" {
		return e.receiveSpaceInvite(ctx, agent, params)
	}
	if method == "обмен.v1" {
		return e.federationAsk(ctx, agent, params)
	}
	if !ok {
		return nil, fmt.Errorf("непонятный вызов %q", method)
	}
	if can == CanSelf {
		// Сёма о себе: адрес, по которому её открывают в браузере. Без
		// способности нарочно: приложение агента открывает по нему экран
		// «Способности», а до разрешения способностей адрес иначе не
		// узнать — Сёма на Mac 6 декабря 2026 открыл адрес подключения
		// (sema.local), и ключ входа, выданный домену, там не сработал.
		// Версия едет тем же ответом: приложение у часов показывает её
		// в строке «UI · Служба · Агент», а та же версия и без того
		// открыта всем в /api/health.
		if strings.TrimPrefix(method, CanSelf+".") != "адрес" {
			return nil, fmt.Errorf("Сёма не отвечает на «%s»", method)
		}
		return map[string]any{"адрес": e.WebAddress(), "версия": version.String()}, nil
	}
	if can == CanGateway {
		// шлюз просит открыть поток: соединение под него открывает
		// Сёма, потому что порт наружу есть только у него
		if !e.AgentAllowed(agent, CanGateway) {
			return nil, fmt.Errorf("способность «%s» агенту «%s» не разрешена — включите её на экране «Агенты»", CanGateway, agent)
		}
		// способность разрешена, но роль важнее: тумблер человек мог
		// оставить у агента, которому потом сменили роль новым приглашением
		if a, ok := e.store.Agent(agent); !ok || AgentRole(a) != RoleGateway {
			return nil, fmt.Errorf("агент «%s» не шлюз: поток открывать не для кого", agent)
		}
		return e.gatewayAsk(ctx, agent, strings.TrimPrefix(method, CanGateway+"."), params)
	}
	if can == CanNotify {
		// уведомления: агент добирает пропущенное и спрашивает счётчик
		if !e.AgentAllowed(agent, CanNotify) {
			return nil, fmt.Errorf("способность «%s» агенту «%s» не разрешена — включите её на экране «Агенты»", CanNotify, agent)
		}
		return e.notifyAsk(ctx, agent, strings.TrimPrefix(method, CanNotify+"."), params)
	}
	if can == CanExecutor {
		return e.executorAsk(ctx, agent, method, params)
	}
	if can != CanMemory {
		return nil, fmt.Errorf("Сёма не отвечает на «%s»: агенту доступны память и уведомления", method)
	}
	if !e.AgentAllowed(agent, CanMemory) {
		return nil, fmt.Errorf("способность «%s» агенту «%s» не разрешена — включите её на экране «Агенты»", CanMemory, agent)
	}
	if method == memoryHistoryRPC {
		return e.historyAsk(ctx, agent, params)
	}
	if method == "память.development.v1" {
		return e.developmentNote(agent, params)
	}
	return e.memoryAsk(ctx, memoryWho(agent, params), strings.TrimPrefix(method, CanMemory+"."), params)
}
