package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
)

const TypeSafeEndpoint = "https://api.typesafe.ai/v1/systemone"
const TypeSafeSpamQuestion = "Это письмо является спамом?"

type TypeSafeSpamResult struct {
	Spam       bool
	Confidence float64
	Model      string
	Usage      Usage
}

// ClassifyTypeSafeSpam отправляет один запрос без повтора и перехода по редиректам.
func ClassifyTypeSafeSpam(ctx context.Context, transport http.RoundTripper, key, model string, letter Email, beforeSend func() error) (TypeSafeSpamResult, bool, error) {
	var result TypeSafeSpamResult
	body, err := json.Marshal(map[string]any{
		"model": model,
		"state": map[string]string{"from": letter.From, "subject": letter.Subject, "snippet": letter.Snippet},
		"questions": map[string]any{"spam": map[string]any{
			"type":         "choice",
			"instructions": TypeSafeSpamQuestion,
			"criteria":     map[string]string{"spam": "Спам", "not_spam": "Не спам"},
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
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if err := ctx.Err(); err != nil {
		return result, false, err
	}
	if err := beforeSend(); err != nil {
		return result, false, err
	}
	resp, err := client.Do(req)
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
	a := reply.Answers["spam"]
	pSpam, spamOK := a.Probabilities["spam"]
	pHam, hamOK := a.Probabilities["not_spam"]
	selected, selectedOK := a.Probabilities[a.Choice]
	if reply.Model == "" || a.Type != "choice" || a.Confidence == nil ||
		!unit(*a.Confidence) || !unit(pSpam) || !unit(pHam) ||
		len(a.Probabilities) != 2 || !spamOK || !hamOK || !selectedOK ||
		math.Abs(pSpam+pHam-1) > 0.02 || selected < math.Max(pSpam, pHam) {
		return result, true, fmt.Errorf("TypeSafe не вернул корректный выбор о спаме")
	}
	result.Spam = a.Choice == "spam"
	result.Confidence = min(*a.Confidence, selected)
	return result, true, nil
}

func unit(v float64) bool { return v >= 0 && v <= 1 }
