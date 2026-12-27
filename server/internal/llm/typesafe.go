package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/decision"
)

const TypeSafeEndpoint = "https://api.typesafe.ai/v1/systemone"
const TypeSafeSpamQuestion = "Это письмо является спамом?"
const typeSafeModelsEndpoint = "https://api.typesafe.ai/v1/models"

func typeSafeClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// TypeSafeModels запрашивает только имена доступных моделей.
func TypeSafeModels(ctx context.Context, transport http.RoundTripper, key string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, typeSafeModelsEndpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := DoModelRequest(typeSafeClient(transport), req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("каталог TypeSafe вернул HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	const maxCatalogBytes = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err != nil || len(raw) > maxCatalogBytes || json.Unmarshal(raw, &reply) != nil {
		return nil, fmt.Errorf("TypeSafe вернул нечитаемый список моделей")
	}
	var names []string
	for _, model := range reply.Models {
		name := strings.TrimSpace(model.Name)
		if name != "" && len(name) <= 80 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("TypeSafe не вернул ни одной модели")
	}
	return names, nil
}

type TypeSafeSpamResult struct {
	Spam       bool
	Confidence float64
	Model      string
	Usage      Usage
}

// ClassifyTypeSafeSpam отправляет один запрос без повтора и перехода по редиректам.
func ClassifyTypeSafeSpam(ctx context.Context, transport http.RoundTripper, key, model string, letter Email, beforeSend func() error) (TypeSafeSpamResult, bool, error) {
	question := decision.Question{ID: "spam", Kind: decision.Classify,
		Criteria: map[string]string{"spam": "Спам", "not_spam": "Не спам"}}
	contract := decision.Request{Scenario: "mail.spam", CriteriaVersion: "1", Questions: []decision.Question{question}}
	result, sent, err := ChooseTypeSafe(ctx, transport, key, model, contract, TypeSafeSpamQuestion,
		map[string]string{"from": letter.From, "subject": letter.Subject, "snippet": letter.Snippet}, beforeSend)
	return TypeSafeSpamResult{Spam: result.Choice == "spam", Confidence: result.Confidence,
		Model: result.Model, Usage: result.Usage}, sent, err
}

type TypeSafeChoiceResult struct {
	Choice     string
	Confidence float64
	Model      string
	Usage      Usage
}

// ChooseTypeSafe задаёт один вопрос с заданными вариантами ответа.
func ChooseTypeSafe(ctx context.Context, transport http.RoundTripper, key, model string,
	contract decision.Request, instructions string, state map[string]string, beforeSend func() error,
) (TypeSafeChoiceResult, bool, error) {
	var result TypeSafeChoiceResult
	if len(contract.Questions) != 1 {
		return result, false, fmt.Errorf("TypeSafe ожидает один вопрос")
	}
	question := contract.Questions[0]
	body, err := json.Marshal(map[string]any{
		"model": model,
		"state": state,
		"questions": map[string]any{question.ID: map[string]any{
			"type":         "choice",
			"instructions": instructions,
			"criteria":     question.Criteria,
		}},
	})
	if err != nil {
		return result, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TypeSafeEndpoint, bytes.NewReader(body))
	if err != nil {
		return result, false, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	if err := ctx.Err(); err != nil {
		return result, false, err
	}
	if err := beforeSend(); err != nil {
		return result, false, err
	}
	resp, err := DoModelRequest(typeSafeClient(transport), req)
	if errors.Is(err, ErrLocalModelsOnly) {
		return result, false, err
	}
	if err != nil {
		return result, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, true, fmt.Errorf("TypeSafe вернул HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type          string             `json:"type"`
			Choice        string             `json:"choice"`
			Confidence    *float64           `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage *struct {
			In  int `json:"input_tokens"`
			Out int `json:"output_tokens"`
		} `json:"usage"`
	}
	const maxReplyBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil || len(raw) > maxReplyBytes || json.Unmarshal(raw, &reply) != nil {
		return result, true, fmt.Errorf("TypeSafe вернул нечитаемый ответ")
	}
	result.Model = reply.Model
	if u := reply.Usage; u != nil && u.In > 0 && u.Out >= 0 {
		result.Usage = Usage{In: u.In, Out: u.Out, Exact: true}
	}
	a := reply.Answers[question.ID]
	answer := decision.Answer{Choice: a.Choice, Confidence: a.Confidence, Probabilities: a.Probabilities}
	decoded := decision.Result{Model: reply.Model, Answers: map[string]decision.Answer{question.ID: answer}}
	if a.Type != "choice" || a.Confidence == nil || len(a.Probabilities) == 0 ||
		len(reply.Answers) != 1 || contract.Validate(decoded) != nil {
		return result, true, fmt.Errorf("TypeSafe не вернул корректный выбор")
	}
	selected := a.Probabilities[a.Choice]
	result.Choice = a.Choice
	result.Confidence = min(*a.Confidence, selected)
	return result, true, nil
}
