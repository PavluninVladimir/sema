package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Обновление агентов (изменение agent-self-update). Выпуски проверяет сам
// агент — через минуту после старта и раз в шесть часов, — а Сёма раз в
// час спрашивает, что он нашёл, и решает момент: в режиме «по кнопке»
// кладёт уведомление, в режиме «сам» просит поставить сразу. Что ставить,
// решает агент: только последний выпуск своего репозитория и только со
// сверкой суммы. Поэтому это не способность — тумблер на экране агента
// не нужен, а вызов идёт мимо AskAgent.

const (
	WorkerAgentUpdates = "agent_updates"

	AgentUpdateAsk  = "ask"  // по кнопке
	AgentUpdateAuto = "auto" // сам

	// agentUpdateStuck — просьба лежит, а агент не вернулся с новой
	// версией и итога нет: у системной службы не стоит установщик
	agentUpdateStuck = 30 * time.Minute
)

// AgentUpdateResult — итог прошлой установки (<дом>/update/result.json).
type AgentUpdateResult struct {
	Version string    `json:"version"`
	From    string    `json:"from,omitempty"`
	OK      bool      `json:"ok"`
	Why     string    `json:"why,omitempty"`
	At      time.Time `json:"at"`
}

// AgentUpdateInfo — что агент знает об обновлении: ответ на
// «обновление.сведения». Хранится у агента в базе как есть.
type AgentUpdateInfo struct {
	Version   string             `json:"version"`
	Latest    string             `json:"latest,omitempty"`
	Page      string             `json:"page,omitempty"`
	Published *time.Time         `json:"published,omitempty"`
	Newer     bool               `json:"newer"`
	Dev       bool               `json:"dev"`
	Checked   *time.Time         `json:"checked,omitempty"`
	Error     string             `json:"error,omitempty"`
	Via       string             `json:"via"`
	Result    *AgentUpdateResult `json:"result,omitempty"`
	// Unsupported — агент не знает методов обновления: он старше 1.0.0 и
	// ставится руками один раз. Пишет Сёма, а не агент
	Unsupported bool `json:"unsupported,omitempty"`
}

// Offer — какой номер можно поставить кнопкой; пусто — нечего. Сборке
// руками последний выпуск предлагается, но сам не ставится.
func (in AgentUpdateInfo) Offer() string {
	if in.Latest == "" || in.Latest == in.Version || in.Unsupported {
		return ""
	}
	if in.Newer || in.Dev {
		return in.Latest
	}
	return ""
}

// AgentUpdateMode — режим агента словом: пусто читается как «по кнопке».
func AgentUpdateMode(a *store.Agent) string {
	if a != nil && a.UpdateMode == AgentUpdateAuto {
		return AgentUpdateAuto
	}
	return AgentUpdateAsk
}

// KnownUpdateMode — слово режима с экрана или из приглашения.
func KnownUpdateMode(s string) (string, bool) {
	switch strings.TrimSpace(s) {
	case "", AgentUpdateAsk, "по кнопке":
		return AgentUpdateAsk, true
	case AgentUpdateAuto, "сам":
		return AgentUpdateAuto, true
	}
	return "", false
}

func agentUpdateKey(name string) string { return "agent-update:" + name }

// AgentUpdate — последние сведения агента, без провода.
func (e *Engine) AgentUpdate(name string) (AgentUpdateInfo, bool) {
	a, ok := e.store.Agent(name)
	if !ok || a.UpdateInfo == "" {
		return AgentUpdateInfo{}, false
	}
	var in AgentUpdateInfo
	if json.Unmarshal([]byte(a.UpdateInfo), &in) != nil {
		return AgentUpdateInfo{}, false
	}
	return in, true
}

// SetAgentUpdateMode — «по кнопке» или «сам». Включённое «сам» при уже
// известной новой версии ставит её сразу, не дожидаясь часа.
func (e *Engine) SetAgentUpdateMode(name, mode, by string) error {
	mode, ok := KnownUpdateMode(mode)
	if !ok {
		return fmt.Errorf("режим обновления «%s» неизвестен: по кнопке или сам", mode)
	}
	a, exists := e.store.Agent(name)
	if !exists {
		return fmt.Errorf("агента «%s» нет", name)
	}
	if AgentUpdateMode(a) == mode {
		return nil
	}
	if err := e.store.SetAgentUpdateMode(name, mode); err != nil {
		return err
	}
	word := map[string]string{AgentUpdateAsk: "по кнопке", AgentUpdateAuto: "сам"}[mode]
	e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление", OK: true, Detail: "режим «" + word + "» · " + by})
	if mode == AgentUpdateAuto && e.agentOnline(name) {
		if in, ok := e.AgentUpdate(name); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			e.decideAgentUpdate(ctx, name, in)
		}
	}
	return nil
}

// callAgentUpdate — вопрос об обновлении по живому проводу. Мимо
// AskAgent нарочно: это не способность, разрешать нечего.
func (e *Engine) callAgentUpdate(ctx context.Context, name, method string, params any) (AgentUpdateInfo, error) {
	e.linkMu.Lock()
	l := e.links[name]
	e.linkMu.Unlock()
	if l == nil {
		return AgentUpdateInfo{}, fmt.Errorf("агент «%s» сейчас не на связи", name)
	}
	if params == nil {
		params = map[string]any{}
	}
	raw, err := l.call(ctx, method, params)
	var in AgentUpdateInfo
	if err != nil {
		// агент до 1.0.0 таких методов не знает: это не беда, а повод
		// поставить первый выпуск руками
		if strings.Contains(err.Error(), "не умеет "+method) {
			in = AgentUpdateInfo{Unsupported: true}
			if a, ok := e.store.Agent(name); ok {
				in.Version = a.Version
			}
			e.saveAgentUpdate(name, in)
			return in, nil
		}
		return in, err
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, fmt.Errorf("ответ агента не разобран: %w", err)
	}
	e.saveAgentUpdate(name, in)
	return in, nil
}

func (e *Engine) saveAgentUpdate(name string, in AgentUpdateInfo) {
	b, _ := json.Marshal(in)
	if err := e.store.SetAgentUpdateInfo(name, string(b)); err != nil {
		log.Printf("агенты: сведения об обновлении «%s» не записаны: %v", name, err)
	}
	e.Changed(agentsScreenID)
}

// CheckAgentUpdate — «Проверить сейчас»: агент спрашивает GitHub.
func (e *Engine) CheckAgentUpdate(ctx context.Context, name string) (AgentUpdateInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	in, err := e.callAgentUpdate(ctx, name, "обновление.проверить", nil)
	e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление.проверить", OK: err == nil && in.Error == "",
		Detail: firstSet(errText(err), in.Error, agentUpdateLine(in))})
	if err != nil {
		return in, err
	}
	e.decideAgentUpdate(ctx, name, in)
	return in, nil
}

// InstallAgentUpdate — попросить агента поставить последний выпуск. Агент
// ставит его сам и возвращается с новой версией; уведомление закрывается
// при этом знакомстве (noteAgentVersion).
func (e *Engine) InstallAgentUpdate(ctx context.Context, name, by string) error {
	in, ok := e.AgentUpdate(name)
	if !ok {
		return fmt.Errorf("агент «%s» ещё не рассказал об обновлении — нажмите «Проверить сейчас»", name)
	}
	if in.Unsupported {
		return fmt.Errorf("агент «%s» обновляться не умеет: он старше 1.0.0, первый выпуск ставится руками (deploy/README.md, раздел «Обновление»)", name)
	}
	want := in.Offer()
	if want == "" {
		return fmt.Errorf("ставить нечего: у агента «%s» последняя версия", name)
	}
	if in.Via == "" {
		return fmt.Errorf("обновление на машине агента «%s» не настроено: службе нужен флаг -update-via (deploy/README.md, раздел «Обновление»)", name)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	got, err := e.callAgentUpdate(ctx, name, "обновление.поставить", map[string]string{"version": want})
	e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление.поставить", OK: err == nil,
		Detail: firstSet(errText(err), in.Version+" → "+want+" · "+by)})
	if err != nil {
		return fmt.Errorf("агент «%s» не взялся ставить %s: %w", name, want, err)
	}
	_ = got
	if err := e.store.SetAgentUpdateAsked(name, want, time.Now().Format(time.RFC3339)); err != nil {
		return err
	}
	log.Printf("агенты: «%s» ставит %s вместо %s (%s)", name, want, in.Version, by)
	_, _ = e.Notify(&store.Notification{
		Key: agentUpdateKey(name), Source: "core", Level: "info",
		Title:   "Агент «" + name + "» ставит " + want,
		Summary: "была " + firstSet(in.Version, "версия не названа") + " · агент вернётся с новой версией сам; не поднимется — вернёт прежнюю",
		Fields: []store.NotifyField{
			{Label: "Было", Value: firstSet(in.Version, "—")},
			{Label: "Ставится", Value: want},
			{Label: "Кто решил", Value: by},
		},
		Actions: []store.NotifyAction{
			{Label: "Открыть агента", Kind: "goto", Screen: AgentScreen(name, ""), Style: "primary"},
		},
	})
	return nil
}

// Состояние просьбы об установке. Просьба помнится до успеха: по ней
// режим «сам» не повторяет номер, который уже не встал, — откат каждый
// час перезапускал бы агента по кругу. Новый выпуск просьбу обходит.
const (
	AgentUpdIdle       = ""           // просьбы нет или она про другой номер
	AgentUpdInstalling = "installing" // агент принял просьбу, ждём его с новой версией
	AgentUpdFailed     = "failed"     // итог установки — неудача
	AgentUpdStuck      = "stuck"      // просьба лежит, а ни версии, ни итога
)

// AgentUpdateState — что с просьбой: состояние и причина словами.
func AgentUpdateState(a *store.Agent, in AgentUpdateInfo) (string, string) {
	asked := a.UpdateAsked
	if asked == "" || asked == a.Version || (in.Latest != "" && in.Latest != asked) {
		return AgentUpdIdle, ""
	}
	askedAt, _ := time.Parse(time.RFC3339, a.UpdateAskedAt)
	if r := in.Result; r != nil && r.Version == asked && !r.OK && !r.At.Before(askedAt.Add(-time.Minute)) {
		return AgentUpdFailed, r.Why
	}
	if !askedAt.IsZero() && time.Since(askedAt) > agentUpdateStuck {
		if in.Via == "request" {
			return AgentUpdStuck, "просьба лежит, а установщик её не забрал"
		}
		return AgentUpdStuck, "агент принял просьбу, но с новой версией не вернулся и итога не оставил"
	}
	return AgentUpdInstalling, ""
}

// decideAgentUpdate — что делать по свежим сведениям: неудача — тревога,
// просьба лежит — предупреждение, ставится — ждать; новая версия —
// уведомление или установка по режиму; новой нет — снять устаревшую
// карточку «вышла».
func (e *Engine) decideAgentUpdate(ctx context.Context, name string, in AgentUpdateInfo) {
	a, ok := e.store.Agent(name)
	if !ok || a.State != store.AgentOK {
		return
	}
	switch state, why := AgentUpdateState(a, in); state {
	case AgentUpdFailed:
		e.agentUpdateFailed(name, a.Version, a.UpdateAsked, why)
		return
	case AgentUpdStuck:
		e.agentUpdateStuck(name, a.UpdateAsked, why, in.Via)
		return
	case AgentUpdInstalling:
		return
	}
	want := in.Offer()
	if want == "" || !in.Newer {
		// новее нет (поставили руками или это сборка руками) — карточка
		// «вышла версия» больше не правда; тревоги снимает человек
		if n, open := e.store.OpenNotificationByKey(agentUpdateKey(name)); open && n.Level != "alert" && n.Level != "warn" {
			e.CloseNotification(agentUpdateKey(name), store.NotifyDone, "ядро")
		}
		return
	}
	if AgentUpdateMode(a) == AgentUpdateAuto && in.Via != "" && !in.Dev {
		if err := e.InstallAgentUpdate(ctx, name, "сам, по режиму агента"); err != nil {
			log.Printf("агенты: «%s» сам не обновился: %v", name, err)
		}
		return
	}
	e.offerAgentUpdate(name, a.Version, in)
}

// sameOpen — открыта ли уже такая карточка: почасовой проход не будит
// человека заново тем же.
func (e *Engine) sameOpen(key, level, version string) bool {
	n, open := e.store.OpenNotificationByKey(key)
	return open && n.Level == level && strings.Contains(n.Title, " "+version)
}

// offerAgentUpdate — уведомление «вышла версия» с кнопкой. Одно на номер:
// почасовой проход не будит человека заново тем же выпуском.
func (e *Engine) offerAgentUpdate(name, have string, in AgentUpdateInfo) {
	key := agentUpdateKey(name)
	if e.sameOpen(key, "info", in.Latest) {
		return
	}
	fields := []store.NotifyField{
		{Label: "Стоит", Value: firstSet(have, in.Version, "—")},
		{Label: "Вышла", Value: in.Latest},
	}
	if in.Page != "" {
		fields = append(fields, store.NotifyField{Label: "Что нового", Value: in.Page})
	}
	actions := []store.NotifyAction{}
	summary := "агент поставит её сам со сверкой суммы и вернёт прежнюю, если новая не поднимется"
	if in.Via == "" {
		summary = "обновление на этой машине не настроено — поставьте руками или добавьте службе -update-via"
		fields = append(fields, store.NotifyField{Label: "Как поставить", Value: "deploy/README.md, раздел «Обновление»", Level: "warn"})
	} else {
		actions = append(actions, store.NotifyAction{Label: "Обновить", Kind: "core", Op: "agent_update", Ref: name, Style: "primary"})
	}
	actions = append(actions,
		store.NotifyAction{Label: "Открыть агента", Kind: "goto", Screen: AgentScreen(name, "")},
		store.NotifyAction{Label: "Скрыть", Kind: "dismiss"})
	_, _ = e.Notify(&store.Notification{
		Key: key, Source: "core", Level: "info",
		Title:   "Для агента «" + name + "» вышла " + in.Latest,
		Summary: summary,
		Fields:  fields,
		Actions: actions,
	})
}

func (e *Engine) agentUpdateFailed(name, have, want, why string) {
	if e.sameOpen(agentUpdateKey(name), "alert", want) {
		return
	}
	e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление", OK: false, Detail: want + ": " + why})
	_, _ = e.Notify(&store.Notification{
		Key: agentUpdateKey(name), Source: "core", Level: "alert",
		Title:   "Агент «" + name + "» не обновился до " + want,
		Summary: why,
		Fields: []store.NotifyField{
			{Label: "Стоит", Value: firstSet(have, "—")},
			{Label: "Не встала", Value: want, Level: "alert"},
			{Label: "Почему", Value: why},
			{Label: "Где подробности", Value: "<дом агента>/update/result.json и журнал агента"},
		},
		Actions: []store.NotifyAction{
			{Label: "Открыть агента", Kind: "goto", Screen: AgentScreen(name, ""), Style: "primary"},
			{Label: "Скрыть", Kind: "dismiss"},
		},
	})
}

func (e *Engine) agentUpdateStuck(name, want, why, via string) {
	if e.sameOpen(agentUpdateKey(name), "warn", want) {
		return
	}
	hint := "журнал агента и <дом агента>/update/apply.log"
	if via == "request" {
		hint = "включён ли установщик на машине: systemctl status semaagent-update.path (у шлюза — semaagent-gate-update.path)"
	}
	e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление", OK: false, Detail: want + ": " + why})
	_, _ = e.Notify(&store.Notification{
		Key: agentUpdateKey(name), Source: "core", Level: "warn",
		Title:   "Агент «" + name + "» не поставил " + want,
		Summary: why,
		Fields: []store.NotifyField{
			{Label: "Ждали", Value: want},
			{Label: "Что проверить", Value: hint},
		},
		Actions: []store.NotifyAction{
			{Label: "Открыть агента", Kind: "goto", Screen: AgentScreen(name, ""), Style: "primary"},
			{Label: "Скрыть", Kind: "dismiss"},
		},
	})
}

// noteAgentVersion — номер из знакомства. Вернулся с запрошенным — уведомление
// закрывается, в журнале «обновился».
func (e *Engine) noteAgentVersion(name, version string) {
	version = strings.TrimSpace(version)
	a, ok := e.store.Agent(name)
	if !ok || version == "" {
		return
	}
	if a.Version != version {
		if err := e.store.SetAgentVersion(name, version); err != nil {
			log.Printf("агенты: версия «%s» не записана: %v", name, err)
			return
		}
		if a.Version != "" {
			e.store.LogAgent(store.AgentUse{Agent: name, What: "версия", OK: true, Detail: a.Version + " → " + version})
		}
	}
	if a.UpdateAsked != "" && a.UpdateAsked == version {
		_ = e.store.SetAgentUpdateAsked(name, "", "")
		e.store.LogAgent(store.AgentUse{Agent: name, What: "обновление", OK: true,
			Detail: "обновился " + firstSet(a.Version, "?") + " → " + version})
		e.CloseNotification(agentUpdateKey(name), store.NotifyDone, "агент")
		log.Printf("агенты: «%s» обновился до %s", name, version)
	}
}

// agentUpdateOnHello — после знакомства: сведения без сети на стороне
// агента. Свою горутину обязательно: знакомство читает тот же провод, по
// которому придёт ответ.
func (e *Engine) agentUpdateOnHello(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	in, err := e.callAgentUpdate(ctx, name, "обновление.сведения", nil)
	if err != nil {
		return
	}
	e.decideAgentUpdate(ctx, name, in)
}

// agentUpdatesPass — задача «Обновления агентов»: сведения у всех на связи.
func (e *Engine) agentUpdatesPass(ctx context.Context) string {
	agents, err := e.store.Agents()
	if err != nil {
		return "ошибка: " + err.Error()
	}
	online, newer, old := 0, 0, 0
	var fails []string
	for _, a := range agents {
		if a.State != store.AgentOK || !e.agentOnline(a.Name) {
			continue
		}
		online++
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		in, err := e.callAgentUpdate(cctx, a.Name, "обновление.сведения", nil)
		if err == nil {
			e.decideAgentUpdate(cctx, a.Name, in)
		}
		cancel()
		switch {
		case err != nil:
			fails = append(fails, a.Name+": "+err.Error())
		case in.Unsupported:
			old++
		case in.Offer() != "":
			newer++
		}
	}
	if online == 0 {
		return "агентов на связи нет"
	}
	out := fmt.Sprintf("на связи %d · есть новее %d", online, newer)
	if old > 0 {
		out += fmt.Sprintf(" · без самообновления %d", old)
	}
	if len(fails) > 0 {
		out += " · не ответили: " + strings.Join(fails, "; ")
	}
	return out
}

// agentOnline — есть ли живой провод.
func (e *Engine) agentOnline(name string) bool {
	e.linkMu.Lock()
	defer e.linkMu.Unlock()
	return e.links[name] != nil
}

// agentUpdateLine — сведения одной строкой для журнала.
func agentUpdateLine(in AgentUpdateInfo) string {
	switch {
	case in.Unsupported:
		return "агент не умеет обновляться"
	case in.Latest == "":
		return "стоит " + in.Version + " · выпусков ещё не видел"
	case in.Offer() != "":
		return "стоит " + in.Version + " · вышла " + in.Latest
	}
	return "стоит " + in.Version + " · последняя"
}

// firstSet — первое непустое.
func firstSet(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
