package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	JevOff        = "off"
	JevShadow     = "shadow"
	JevActive     = "active"
	JevPolicyKey  = "mail.jev.policy"
	jevReportKey  = "mail.jev.report"
	jevConsumer   = "core:jev-mail"
	MailSpamSkill = "decision-mail-spam"
)

func (e *Engine) mailSpamSkillText() string {
	if skill, ok := e.store.Skill(MailSpamSkill); ok && skill.Enabled {
		return skill.Text
	}
	return ""
}

func (e *Engine) RefreshJevCatalog(ctx context.Context) error {
	key := e.ProviderKey(TypeSafeProvider)
	if key == "" {
		return fmt.Errorf("задайте ключ API в карточке TypeSafe")
	}
	ids, err := llm.TypeSafeModels(e.profileModelContext(ctx), e.jevTransport, key)
	if err != nil {
		return err
	}
	catalog := make([]CatalogModel, 0, len(ids))
	for _, id := range ids {
		catalog = append(catalog, CatalogModel{ID: id})
	}
	return e.RememberCatalog(TypeSafeProvider, catalog)
}

type JevPolicy struct {
	Connection           string `json:"connection,omitempty"`
	Route                string `json:"route,omitempty"`
	Mode                 string
	Model                string
	TimeoutMS            int
	Parallel             int
	ConfidencePercent    int
	DailyMicros          int64
	AttemptMicros        int64
	InputUSDPerMillion   float64
	OutputUSDPerMillion  float64
	ThresholdsAgreed     bool
	MaxFalseSpamPercent  float64
	MaxMissedSpamPercent float64
	MaxP95MS             int64
}

func (e *Engine) JevPolicy() JevPolicy {
	var policy JevPolicy
	if err := json.Unmarshal([]byte(e.store.SettingText(jevPolicyDef)), &policy); err != nil {
		_ = json.Unmarshal([]byte(jevPolicyDef.Default), &policy)
	}
	return policy
}

func validJevNumber(v, max float64) bool {
	return v >= 0 && v <= max
}

// JevPolicyErrors содержит ошибки по параметрам политики.
type JevPolicyErrors map[string]string

func (e JevPolicyErrors) Error() string {
	if len(e) == 1 {
		for _, message := range e {
			return message
		}
	}
	return "исправьте параметры Jev"
}

func (e *Engine) SaveJevPolicy(policy JevPolicy) error {
	e.jevMu.Lock()
	defer e.jevMu.Unlock()
	policy.Model = strings.TrimSpace(policy.Model)
	invalid := JevPolicyErrors{}
	switch policy.Mode {
	case JevOff, JevShadow, JevActive:
	default:
		invalid["mode"] = "выберите режим Jev"
	}
	if policy.Model == "" || len(policy.Model) > 80 {
		invalid["model"] = "укажите короткий идентификатор модели"
	}
	if policy.TimeoutMS < 50 || policy.TimeoutMS > 5000 {
		invalid["timeout"] = "укажите тайм-аут от 50 до 5000 мс"
	}
	if policy.Parallel < 1 || policy.Parallel > 16 {
		invalid["parallel"] = "укажите от 1 до 16 одновременных вызовов"
	}
	if policy.ConfidencePercent < 1 || policy.ConfidencePercent > 100 {
		invalid["confidence"] = "укажите уверенность от 1 до 100%"
	}
	if policy.AttemptMicros < 0 || (policy.Mode != JevOff && policy.AttemptMicros == 0) {
		invalid["attempt"] = "укажите лимит на попытку больше нуля"
	}
	if policy.DailyMicros < 0 || (policy.Mode != JevOff && policy.DailyMicros == 0) {
		invalid["daily"] = "укажите дневной бюджет больше нуля"
	} else if policy.DailyMicros < policy.AttemptMicros {
		invalid["daily"] = "дневной бюджет должен покрывать лимит на попытку"
	}
	if !validJevNumber(policy.InputUSDPerMillion, 100000) {
		invalid["input"] = "укажите цену от 0 до 100 000 USD"
	}
	if !validJevNumber(policy.OutputUSDPerMillion, 100000) {
		invalid["output"] = "укажите цену от 0 до 100 000 USD"
	}
	if !validJevNumber(policy.MaxFalseSpamPercent, 100) {
		invalid["false_spam"] = "укажите долю от 0 до 100%"
	}
	if !validJevNumber(policy.MaxMissedSpamPercent, 100) {
		invalid["missed"] = "укажите долю от 0 до 100%"
	}
	if policy.MaxP95MS < 0 {
		invalid["p95"] = "укажите задержку 0 мс или больше"
	} else if policy.ThresholdsAgreed && policy.MaxP95MS == 0 {
		invalid["p95"] = "для согласованных порогов укажите задержку больше 0 мс"
	}
	if len(invalid) > 0 {
		return invalid
	}
	if policy.Mode != JevOff && policy.Connection != "" && !e.DecisionReady(policy) {
		return fmt.Errorf("проверьте подключение модели решений")
	}
	if policy.Mode != JevOff && !e.DecisionReady(policy) {
		return fmt.Errorf("задайте ключ API в карточке TypeSafe")
	}
	if policy.Mode == JevActive && e.approvedJevModel(policy) == "" {
		return JevPolicyErrors{"mode": "активный режим доступен после пройденного теневого прогона с этими настройками"}
	}
	data, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return e.store.SaveSetting(jevPolicyDef, string(data))
}

func (e *Engine) approvedJevModel(policy JevPolicy) string {
	report, ok := e.JevReport()
	if !ok || !report.Passed || report.Policy != e.jevPolicyID(policy) {
		return ""
	}
	return report.Model
}

func (e *Engine) jevPolicyID(policy JevPolicy) string {
	policy.Mode = ""
	baseline := e.Role(RoleFilter).Model
	if baseline == "" {
		baseline = e.ActiveProvider()
	}
	data, _ := json.Marshal(struct {
		Policy JevPolicy
		Model  string
		Prompt string
		Skill  string
	}{policy, baseline, llm.SpamPrompt, e.mailSpamSkillText()})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func jevMailRef(m *store.Message) string {
	return fmt.Sprintf("mail:%x", sha256.Sum256([]byte(m.MessageID)))
}

func (e *Engine) classifyMail(ctx context.Context, m *store.Message, examples string) {
	policy := e.JevPolicy()
	mode := policy.Mode
	approvedModel := ""
	if mode == JevActive {
		approvedModel = e.approvedJevModel(policy)
		if approvedModel == "" {
			mode = JevShadow
		}
	}
	if (mode == JevShadow || mode == JevActive) && m.MessageID != "" {
		ref := jevMailRef(m)
		result, _, sent, err := e.askJevMail(ctx, m, policy, ref)
		if err == nil && mode == JevActive && result.Model == approvedModel &&
			jevConfident(policy, result) && e.JevPolicy() == policy && e.jevMailAllowed(m, jevMailText(m)) {
			m.Status = store.StatusInboxOK
			if result.Spam {
				m.Status = store.StatusPending
			}
			m.Confidence = result.Confidence
			m.Reason = "оценка спама TypeSafe Jev"
			if policy.Connection != "" {
				m.Reason = "оценка спама · " + policy.Connection
			}
			return
		}
		e.classify(ctx, e.filterModel(m), m, examples)
		if sent {
			if err := e.store.RecordMailJevBaseline(ref, m.Status); err != nil {
				log.Printf("Jev: не записался результат фильтра: %v", err)
			}
		}
		return
	}
	e.classify(ctx, e.filterModel(m), m, examples)
}

func jevConfident(policy JevPolicy, result llm.TypeSafeSpamResult) bool {
	return result.Confidence*100 >= float64(policy.ConfidencePercent)
}

func jevMailText(m *store.Message) string {
	return m.FromAddr + "\n" + m.Subject + "\n" + m.Snippet
}

func (e *Engine) jevMailAllowed(m *store.Message, text string) bool {
	if e.protectedProfile() || e.MailboxReadOnly(m.Account) || e.mailboxClosedForCloud(m.Account) {
		return false
	}
	class := e.ClassOfMessage(m)
	if allowed, _ := e.outsideCut(true, class, m.FromAddr); !allowed {
		return false
	}
	ctx := llm.WithSubject(context.Background(), store.ClassMsg, m.ID)
	return e.beforeModel(ctx, text, true).Allow
}

func (e *Engine) askJevMail(ctx context.Context, m *store.Message, policy JevPolicy, ref string) (llm.TypeSafeSpamResult, int64, bool, error) {
	var result llm.TypeSafeSpamResult
	skipped := errors.New("Jev недоступен для этого письма")
	if policy.AttemptMicros <= 0 || policy.DailyMicros < policy.AttemptMicros || policy.Parallel < 1 ||
		policy.TimeoutMS < 50 || policy.TimeoutMS > 5000 {
		return result, 0, false, skipped
	}
	key := e.decisionKey(policy)
	if !e.DecisionReady(policy) {
		return result, 0, false, skipped
	}
	letter := llm.Email{From: clip(m.FromAddr, 512), Subject: clip(m.Subject, 1024), Snippet: clip(m.Snippet, 2500)}
	text := jevMailText(m)
	ctx, cancel := context.WithTimeout(llm.WithConsumer(llm.WithSubject(ctx, store.ClassMsg, m.ID), jevConsumer),
		time.Duration(policy.TimeoutMS)*time.Millisecond)
	defer cancel()
	start := time.Now()
	deadline, _ := ctx.Deadline()
	reserved := false
	result, sent, err := e.decideSpam(e.profileModelContext(ctx), policy, key, letter, func() error {
		if !e.jevMailAllowed(m, text) || e.JevPolicy() != policy || !e.DecisionReady(policy) || e.decisionKey(policy) != key {
			return skipped
		}
		if err := e.budgetCheck(ctx); err != nil {
			return err
		}
		var err error
		reserved, err = e.store.ReserveJevAttempt(ref, time.Now(), deadline, policy.AttemptMicros, policy.DailyMicros, policy.Parallel)
		if err != nil {
			return err
		}
		if !reserved || !e.jevMailAllowed(m, text) || e.JevPolicy() != policy || !e.DecisionReady(policy) || e.decisionKey(policy) != key {
			return skipped
		}
		return ctx.Err()
	})
	if !sent {
		if reserved {
			if err := e.store.ReleaseJevAttempt(ref); err != nil {
				log.Printf("Jev: не удалось снять резерв: %v", err)
			}
		}
		return result, 0, false, err
	}
	if err == nil {
		err = ctx.Err()
	}
	cost := jevAttemptCost(policy, result.Usage)
	outcome := "ошибка"
	if err == nil {
		outcome = "не спам"
		if result.Spam {
			outcome = "спам"
		}
	}
	if err := e.store.FinishJevAttempt(ref, outcome, result.Confidence, time.Since(start), cost); err != nil {
		log.Printf("Jev: не удалось записать результат: %v", err)
	}
	if policy.Connection == "" {
		usage := result.Usage
		usage.Cost, usage.Currency, usage.CostEstimated = float64(cost)/1e6, "USD", true
		sentText := letter.From + "\n" + letter.Subject + "\n" + letter.Snippet + "\n" + llm.TypeSafeSpamQuestion
		callCtx := llm.WithClass(ctx, e.ClassOfMessage(m))
		llm.Report(callCtx, TypeSafeProvider+" · "+policy.Model, "decide", sentText, outcome, usage, start, err)
	}
	return result, cost, true, err
}

func jevAttemptCost(policy JevPolicy, usage llm.Usage) int64 {
	if !usage.Exact || (policy.InputUSDPerMillion == 0 && policy.OutputUSDPerMillion == 0) {
		return policy.AttemptMicros
	}
	return int64(math.Ceil(float64(usage.In)*policy.InputUSDPerMillion + float64(usage.Out)*policy.OutputUSDPerMillion))
}
