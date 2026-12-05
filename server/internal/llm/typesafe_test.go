package llm

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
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
