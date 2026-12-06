package llm

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/decision"
)

type jevTransportFunc func(*http.Request) (*http.Response, error)

func (f jevTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTypeSafeOneSpamQuestion(t *testing.T) {
	client := jevTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != TypeSafeEndpoint || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("неожиданный запрос: %s %s", r.Method, r.URL)
		}
		var payload struct {
			Model     string
			State     map[string]string
			Questions map[string]struct {
				Type         string
				Instructions string
				Criteria     map[string]string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		q := payload.Questions["spam"]
		if payload.Model != "jev-latest" || payload.State["subject"] != "Тема" || len(payload.Questions) != 1 ||
			q.Type != "choice" || q.Instructions != TypeSafeSpamQuestion || len(q.Criteria) != 2 ||
			q.Criteria["spam"] != "Спам" || q.Criteria["not_spam"] != "Не спам" {
			t.Fatalf("неверный контракт: %+v", payload)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{
			"model":"jev-1.14.0","answers":{"spam":{
				"type":"choice","choice":"spam","confidence":0.93,
				"probabilities":{"spam":0.98,"not_spam":0.02}}},
			"usage":{"input_tokens":42,"output_tokens":5}
		}`))}, nil
	})
	v, sent, err := ClassifyTypeSafeSpam(t.Context(), client, "test-key", "jev-latest", Email{Subject: "Тема"}, func() error { return nil })
	if err != nil || !sent || !v.Spam || v.Confidence != 0.93 || v.Usage.In != 42 || v.Model != "jev-1.14.0" {
		t.Fatalf("ответ %+v, отправлен %t, ошибка %v", v, sent, err)
	}

	denied := errors.New("передача запрещена")
	none := jevTransportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("запрос ушёл после запрета")
		return nil, nil
	})
	_, sent, err = ClassifyTypeSafeSpam(t.Context(), none, "test-key", "jev-latest", Email{}, func() error { return denied })
	if sent || !errors.Is(err, denied) {
		t.Fatalf("передача при запрете: отправлен %t, ошибка %v", sent, err)
	}
}

func FuzzTypeSafeSpamAnswer(f *testing.F) {
	valid := `{"model":"jev-test","answers":{"spam":{"type":"choice","choice":"spam","confidence":0.95,"probabilities":{"spam":0.98,"not_spam":0.02}}}}`
	for _, seed := range []string{
		valid,
		valid + "junk",
		strings.Replace(valid, `"choice":"spam"`, `"choice":"unknown"`, 1),
		strings.Replace(valid, `"confidence":0.95`, `"confidence":2`, 1),
		`{"answers":null}`,
		"{",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, answer string) {
		client := jevTransportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))}, nil
		})
		result, sent, err := ClassifyTypeSafeSpam(t.Context(), client, "test-key", "jev-test", Email{}, func() error { return nil })
		if !sent {
			t.Fatal("подставной HTTP-запрос не был выполнен")
		}
		if err == nil && (result.Model == "" || !decision.Probability(result.Confidence) || !json.Valid([]byte(answer)) || len(answer) > 64<<10) {
			t.Fatalf("принят некорректный ответ: %+v", result)
		}
	})
}
