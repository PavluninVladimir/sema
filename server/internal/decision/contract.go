package decision

import (
	"fmt"
	"math"
)

type Operation string

const (
	Classify Operation = "classify"
	Choose   Operation = "choose"
	Score    Operation = "score"
	Rank     Operation = "rank"
	Verify   Operation = "verify"
)

type Question struct {
	ID       string
	Kind     Operation
	Criteria map[string]string
	Min, Max int
}

type Answer struct {
	Choice        string
	Probabilities map[string]float64
	Confidence    *float64
	Score         *int
	Rank          []string
	Verified      *bool
	Insufficient  bool
}

type Request struct {
	Scenario, CriteriaVersion string
	Questions                 []Question
}

type Result struct {
	Model   string
	Answers map[string]Answer
}

// Validate проверяет только контракт. Допуск к действию остаётся у сценария.
func (req Request) Validate(result Result) error {
	if req.Scenario == "" || req.CriteriaVersion == "" || len(req.Questions) == 0 ||
		result.Model == "" || len(req.Questions) != len(result.Answers) {
		return fmt.Errorf("неполное семантическое решение")
	}
	seen := make(map[string]bool, len(req.Questions))
	for _, q := range req.Questions {
		answer, ok := result.Answers[q.ID]
		if q.ID == "" || seen[q.ID] || !ok {
			return fmt.Errorf("нет однозначного ответа на вопрос %q", q.ID)
		}
		seen[q.ID] = true
		if err := q.Validate(answer); err != nil {
			return fmt.Errorf("вопрос %q: %w", q.ID, err)
		}
	}
	return nil
}

func (q Question) Validate(a Answer) error {
	if a.Confidence != nil && !Probability(*a.Confidence) {
		return fmt.Errorf("некорректная уверенность")
	}
	hasChoice := a.Choice != "" || len(a.Probabilities) != 0
	hasScore, hasRank, hasVerify := a.Score != nil, len(a.Rank) != 0, a.Verified != nil
	if (hasChoice && q.Kind != Classify && q.Kind != Choose) || (hasScore && q.Kind != Score) ||
		(hasRank && q.Kind != Rank) || (hasVerify && q.Kind != Verify) ||
		(a.Insufficient && (hasChoice || hasScore || hasRank || hasVerify)) {
		return fmt.Errorf("поля ответа не соответствуют операции или статусу")
	}
	switch q.Kind {
	case Classify, Choose:
		if len(q.Criteria) < 2 {
			return fmt.Errorf("укажите допустимые варианты")
		}
		if !a.Insufficient {
			if _, allowed := q.Criteria[a.Choice]; !allowed {
				return fmt.Errorf("выбран неизвестный вариант")
			}
			if len(a.Probabilities) != 0 && !q.validDistribution(a) {
				return fmt.Errorf("некорректные вероятности вариантов")
			}
		}
	case Score:
		if q.Min >= q.Max || (!a.Insufficient && (a.Score == nil || *a.Score < q.Min || *a.Score > q.Max)) {
			return fmt.Errorf("оценка вне заданной шкалы")
		}
	case Rank:
		if len(q.Criteria) == 0 || (!a.Insufficient && !q.validRank(a.Rank)) {
			return fmt.Errorf("ранжирование должно включать допустимые варианты по одному разу")
		}
	case Verify:
		if !a.Insufficient && a.Verified == nil {
			return fmt.Errorf("нет результата проверки")
		}
	default:
		return fmt.Errorf("неизвестная операция %q", q.Kind)
	}
	return nil
}

func (q Question) validDistribution(a Answer) bool {
	if len(a.Probabilities) != len(q.Criteria) {
		return false
	}
	selected, ok := a.Probabilities[a.Choice]
	if !ok {
		return false
	}
	total := 0.0
	for candidate := range q.Criteria {
		p, ok := a.Probabilities[candidate]
		if !ok || !Probability(p) || p > selected {
			return false
		}
		total += p
	}
	return math.Abs(total-1) <= 0.02
}

func (q Question) validRank(rank []string) bool {
	if len(rank) != len(q.Criteria) {
		return false
	}
	seen := make(map[string]bool, len(rank))
	for _, id := range rank {
		if _, ok := q.Criteria[id]; !ok || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func Probability(v float64) bool { return v >= 0 && v <= 1 }
