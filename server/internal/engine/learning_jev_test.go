package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/llm"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestJevAddsAdviceToLearningDraft(t *testing.T) {
	e, st, _ := newJevTestEngine(t)
	if err := e.SetLearnJev(true); err != nil {
		t.Fatal(err)
	}
	chat, err := st.CreateChat("Исходный заголовок")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	e.jevTransport = mailJevTransportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var data struct {
			State     map[string]string
			Questions map[string]json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		if data.State["draft"] != "Сначала сверь число строк с итогом." ||
			len(data.State) != 2 || data.State["experience"] == "" || len(data.Questions) != 1 || data.Questions["review"] == nil {
			t.Fatalf("Jev получил лишние данные или неверный вопрос: %+v", data)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
			`{"model":"jev-test","answers":{"review":{"type":"choice","choice":"reusable","confidence":0.97,"probabilities":{"reusable":0.97,"needs_check":0.02,"insufficient":0.01}}}}`))}, nil
	})
	proposed := &store.Skill{Name: "sum-check", Title: "Проверка суммы", Text: "Сначала сверь число строк с итогом."}
	for i := 0; i < 2; i++ {
		if err := e.proposeSkillDraft(t.Context(), proposed, store.DraftExperience, "Исходный заголовок", "", chat); err != nil {
			t.Fatal(err)
		}
	}
	d, ok := st.OpenDraftFor(proposed.Name)
	if !ok || !strings.Contains(d.Judge, "Jev") || calls != 1 {
		t.Fatalf("черновик без единственной оценки Jev: %+v, запросов %d", d, calls)
	}
	if _, found := st.Skill(proposed.Name); found {
		t.Fatal("оценка сама применила скилл")
	}
	notice, ok := st.OpenNotificationByKey("skill:" + d.ID)
	if !ok || len(notice.Fields) < 2 || !strings.Contains(notice.Fields[1].Value, "Jev") {
		t.Fatalf("в уведомлении нет результата проверки: %+v", notice)
	}
}

func TestJevLearningFallsBackAndRespectsPermissions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wantCalls int
	}{
		{"выключен", 0}, {"секретный черновик", 0}, {"закрытый источник", 0}, {"бюджет исчерпан", 0},
		{"неверный ответ", 1}, {"низкая уверенность", 1}, {"выключен во время запроса", 1}, {"тайм-аут", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, st, policy := newJevTestEngine(t)
			if err := e.SetLearnJev(tc.name != "выключен"); err != nil {
				t.Fatal(err)
			}
			chat, err := st.CreateChat("Учебный чат")
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			text := "Сначала сверь число строк с итогом."
			switch tc.name {
			case "секретный черновик":
				text = "Номер паспорта 1234 567890"
			case "закрытый источник":
				ctx = llm.WithClass(ctx, store.ClassSecret)
			case "бюджет исчерпан", "тайм-аут":
				policy.DailyMicros, policy.TimeoutMS = policy.AttemptMicros, 50
				if err := e.SaveJevPolicy(policy); err != nil {
					t.Fatal(err)
				}
				if tc.name == "бюджет исчерпан" {
					now := time.Now()
					ok, err := st.ReserveJevAttempt("работа почты", now, now.Add(time.Second),
						policy.AttemptMicros, policy.DailyMicros, policy.Parallel)
					if err != nil || !ok {
						t.Fatalf("почтовый резерв: %v, %v", ok, err)
					}
				}
			}
			calls := 0
			e.jevTransport = mailJevTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				switch tc.name {
				case "неверный ответ":
					return nil, errors.New("сервис не ответил")
				case "низкая уверенность":
					return reviewResponse(0.55), nil
				case "выключен во время запроса":
					if err := e.SetLearnJev(false); err != nil {
						t.Fatal(err)
					}
					return reviewResponse(0.97), nil
				case "тайм-аут":
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				t.Fatal("данные ушли при запрете")
				return nil, nil
			})
			for _, name := range []string{"new-skill", "another-skill"} {
				skill := &store.Skill{Name: name, Title: "Проверка", Text: text}
				if err := e.proposeSkillDraft(ctx, skill, store.DraftFix, "работа", "", chat); err != nil {
					t.Fatal(err)
				}
				d, ok := st.OpenDraftFor(name)
				if !ok || d.Judge != "" {
					t.Fatalf("при сбое Jev не сохранился обычный черновик: %+v", d)
				}
				if tc.name != "тайм-аут" {
					break
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("запросов %d, ожидали %d", calls, tc.wantCalls)
			}
		})
	}
}

func reviewResponse(confidence float64) *http.Response {
	body := fmt.Sprintf(`{"model":"jev-test","answers":{"review":{"type":"choice","choice":"reusable","confidence":%.2f,"probabilities":{"reusable":0.97,"needs_check":0.02,"insufficient":0.01}}}}`, confidence)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}
