package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type JevSample struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

type JevMetrics struct {
	FalseSpamPercent  float64  `json:"false_spam_percent"`
	MissedSpamPercent float64  `json:"missed_spam_percent"`
	P95MS             int64    `json:"p95_ms"`
	USDPer1000        *float64 `json:"usd_per_1000"`
}

type JevEvaluation struct {
	At             time.Time   `json:"at"`
	Policy         string      `json:"policy"`
	Model          string      `json:"model"`
	Samples        int         `json:"samples"`
	Confident      int         `json:"confident"`
	Unavailable    int         `json:"unavailable"`
	BaselineErrors int         `json:"baseline_errors"`
	Baseline       JevMetrics  `json:"baseline"`
	WithJev        JevMetrics  `json:"with_jev"`
	Jev            *JevMetrics `json:"jev,omitempty"`
	Passed         bool        `json:"passed"`
}

func (e *Engine) JevReport() (JevEvaluation, bool) {
	var report JevEvaluation
	err := json.Unmarshal([]byte(e.store.Setting(jevReportKey, "")), &report)
	return report, err == nil && report.Samples > 0
}

type jevObservation struct {
	expectedSpam bool
	spam         bool
	elapsed      time.Duration
	usd          float64
	priced       bool
}

func jevMetrics(data []jevObservation) JevMetrics {
	var spam, ham, falseSpam, missed int
	var cost float64
	priced := true
	latencies := make([]time.Duration, 0, len(data))
	for _, v := range data {
		if v.expectedSpam {
			spam++
			if !v.spam {
				missed++
			}
		} else {
			ham++
			if v.spam {
				falseSpam++
			}
		}
		priced = priced && v.priced
		cost += v.usd
		latencies = append(latencies, v.elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p95 := latencies[(len(latencies)*95+99)/100-1]
	result := JevMetrics{
		FalseSpamPercent:  float64(falseSpam) * 100 / float64(ham),
		MissedSpamPercent: float64(missed) * 100 / float64(spam),
		P95MS:             int64(math.Ceil(float64(p95) / float64(time.Millisecond))),
	}
	if priced {
		cost *= 1000 / float64(len(data))
		result.USDPer1000 = &cost
	}
	return result
}

// RunJevEvaluation сравнивает модели без изменения ручной разметки и статусов.
func (e *Engine) RunJevEvaluation(ctx context.Context, sample []JevSample) (JevEvaluation, error) {
	var report JevEvaluation
	if !e.jevBenchmarkRunning.CompareAndSwap(false, true) {
		return report, fmt.Errorf("прогон Jev уже идёт")
	}
	defer e.jevBenchmarkRunning.Store(false)
	policy := e.JevPolicy()
	if policy.Mode != JevShadow || !policy.ThresholdsAgreed || policy.MaxP95MS <= 0 ||
		policy.AttemptMicros <= 0 || e.ProviderKey(TypeSafeProvider) == "" {
		return report, fmt.Errorf("для прогона нужны тень, ключ TypeSafe, бюджет и согласованные пороги")
	}

	ids, err := validateJevSample(sample)
	if err != nil {
		return report, err
	}
	for _, entry := range sample {
		m, err := e.store.Message(entry.ID)
		if err != nil || m.Direction == "out" || !e.jevMailAllowed(m, jevMailText(m)) {
			return report, fmt.Errorf("письмо %d отсутствует, исходящее или закрыто для TypeSafe", entry.ID)
		}
	}

	report = JevEvaluation{At: time.Now().UTC(), Policy: e.jevPolicyID(policy), Samples: len(sample)}
	var baseline, candidate, direct []jevObservation
	modelMismatch, confidentSpam, confidentHam := false, false, false
	directSpam, directHam := false, false
	for _, entry := range sample {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		start := time.Now()
		m, err := e.store.Message(entry.ID)
		if err != nil {
			return report, err
		}
		ref := fmt.Sprintf("eval:%d:%d", report.At.UnixNano(), entry.ID)
		expected := entry.Label == "спам"

		vec, _ := e.embedIfAllowed(ctx, embText(m.FromAddr, m.Subject, m.Snippet))
		examples := e.ragExamplesExcept(vec, ids)
		prepare := time.Since(start)

		jevStart := time.Now()
		verdict, cost, _, err := e.askJevMail(ctx, m, policy, ref)
		jevElapsed := time.Since(jevStart)
		if err != nil {
			report.Unavailable++
		} else if report.Model == "" {
			report.Model = verdict.Model
		} else if report.Model != verdict.Model {
			modelMismatch = true
		}

		if err == nil {
			direct = append(direct, jevObservation{expectedSpam: expected, spam: verdict.Spam,
				elapsed: prepare + jevElapsed, usd: float64(cost) / 1e6, priced: true})
			directSpam = directSpam || expected
			directHam = directHam || !expected
		}

		current := e.measureJevBaseline(ctx, m, examples, expected)
		if current.elapsed == 0 {
			report.BaselineErrors++
		}
		current.elapsed += prepare
		baseline = append(baseline, current)
		combined := current
		combined.elapsed += jevElapsed
		combined.usd += float64(cost) / 1e6
		if err == nil && jevConfident(policy, verdict) {
			report.Confident++
			combined.spam = verdict.Spam
			combined.elapsed = jevElapsed + prepare
			combined.usd = float64(cost) / 1e6
			combined.priced = true
			confidentSpam = confidentSpam || expected
			confidentHam = confidentHam || !expected
		}
		candidate = append(candidate, combined)
	}
	report.Baseline, report.WithJev = jevMetrics(baseline), jevMetrics(candidate)
	if directSpam && directHam {
		metrics := jevMetrics(direct)
		report.Jev = &metrics
	}
	report.Passed = !modelMismatch && confidentSpam && confidentHam && report.Unavailable == 0 &&
		report.BaselineErrors == 0 &&
		report.WithJev.FalseSpamPercent <= policy.MaxFalseSpamPercent &&
		report.WithJev.MissedSpamPercent <= policy.MaxMissedSpamPercent &&
		report.WithJev.P95MS <= policy.MaxP95MS
	e.jevMu.Lock()
	defer e.jevMu.Unlock()
	if e.JevPolicy() != policy || report.Policy != e.jevPolicyID(policy) {
		return report, fmt.Errorf("настройки изменились во время прогона")
	}
	data, err := json.Marshal(report)
	if err != nil {
		return report, err
	}
	return report, e.store.SetSetting(jevReportKey, string(data))
}

func validateJevSample(sample []JevSample) (map[int64]bool, error) {
	ids := make(map[int64]bool, len(sample))
	var spam, ham bool
	for _, entry := range sample {
		if entry.ID <= 0 || ids[entry.ID] {
			return nil, fmt.Errorf("нужны уникальные положительные ID писем")
		}
		ids[entry.ID] = true
		switch entry.Label {
		case "спам":
			spam = true
		case "не спам":
			ham = true
		default:
			return nil, fmt.Errorf("метка для письма %d должна быть «спам» или «не спам»", entry.ID)
		}
	}
	if !spam || !ham {
		return nil, fmt.Errorf("в выборке нужны оба класса писем")
	}
	return ids, nil
}

func (e *Engine) measureJevBaseline(ctx context.Context, m *store.Message, examples string, expected bool) jevObservation {
	observation := jevObservation{expectedSpam: expected, priced: true}
	ctx = llm.WithConsumer(ctx, "core:jev-evaluation")
	ctx = llm.WithCallObserver(ctx, func(call llm.Call) {
		cost, currency := call.Usage.Cost, call.Usage.Currency
		if cost == 0 {
			cost, currency = e.costOfUsage(e.Role(RoleFilter).Model, call.Usage)
		}
		if strings.EqualFold(currency, "USD") {
			observation.usd += cost
		} else if e.ModelIsRemote(e.Role(RoleFilter).Model) {
			observation.priced = false
		}
	})
	start := time.Now()
	current := *m
	current.Reason = ""
	e.classify(ctx, e.filterModel(&current), &current, examples)
	observation.spam = current.Status == store.StatusPending
	switch {
	case strings.HasPrefix(current.Reason, "ошибка классификации"),
		strings.HasPrefix(current.Reason, "фильтр не работал"),
		strings.HasPrefix(current.Reason, "LLM-провайдер не настроен"),
		current.Reason == reasonNoTrusted:
		observation.priced = false
	default:
		observation.elapsed = time.Since(start)
	}
	return observation
}
