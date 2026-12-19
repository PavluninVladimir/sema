package engine

import (
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const harnessPlan = "```sema-plan\nцель: задача в Planner\n1. Создать задачу в Planner\n```"
const harnessWrite = "```sema-mcp:planner\n{\"tool\":\"task_create\",\"args\":{\"title\":\"Сверить пример\"}}\n```"
const harnessStep = "```sema-step:done создано\n```"
const harnessDone = "```sema-done:создано\n```"

// В макете создание требует подтверждения. Сверяем запись поручения,
// карточку и запись журнала независимо от слов модели.
func TestHarnessPendingCompletion(t *testing.T) {
	for _, tc := range []struct{ name, first, second string }{
		{"step", "Готово.\n" + harnessWrite + "\n" + harnessStep, ""},
		{"assignment", harnessDone + "\n" + harnessWrite, ""},
		{"next_step", harnessWrite, harnessStep},
		{"next_assignment", harnessWrite, harnessDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := harnessFixture(t, harnessPlan, tc.first, tc.second)
			f.ask(t, "Создай задачу в Planner")
			f.pass(t)
			if tc.second != "" {
				f.ask(t, "Какой сейчас статус?")
				if got := len(f.model.Prompts()); got != 3 {
					t.Fatalf("нужны три обращения, получено %d", got)
				}
			}
			a := f.assignment(t)
			cards := f.cards(t)
			if len(cards) != 1 || cards[0].MCP.Tool != "task_create" || cards[0].MCP.Status != "pending" {
				t.Fatalf("нужна одна карточка создания в ожидании, получено %+v", cards)
			}
			if events, err := f.st.MCPLog("planner", 10); err != nil || len(events) != 1 || events[0].State() != store.MCPUseWaiting {
				t.Fatalf("нужна одна запись ожидания, получено %+v, ошибка %v", events, err)
			}
			if strings.Contains(f.lastAnswer(t), "Готово.") {
				t.Error("пользователь получил ложное подтверждение")
			}
			t.Logf("поручение=%s, шаги=%s, MCP=pending, журнал=waiting", a.State, stepStates(a))
			if a.State != store.AssignActive || stepStates(a) != "1:todo" {
				t.Error("поручение завершилось без выполнения действия")
			}
		})
	}
}

func TestHarnessUnknownStep(t *testing.T) {
	f := harnessFixture(t, harnessPlan, "```sema-step:pending нет результата\n```")
	f.ask(t, "Создай задачу в Planner")
	f.pass(t)
	a := f.assignment(t)
	if a.State != store.AssignActive || stepStates(a) != "1:todo" {
		t.Fatalf("неизвестный статус принят за успех, поручение=%s, шаги=%s", a.State, stepStates(a))
	}
}

// Сценарная модель и локальная база. Описания инструмента достаточно
// для запроса согласия. Сетевой сервер для этого теста не нужен.
func harnessFixture(t *testing.T, answers ...string) *mcpChatFix {
	t.Helper()
	e, st := newTestEngine(t, "", nil)
	// Зеркало поручения в трекере не относится к действию самого шага.
	if err := st.SetSetting(assignTrackerKey, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMCPServer(&store.MCPServer{
		Name: "planner", URL: "https://planner.example.org/mcp", Enabled: true, Chat: true,
		Class: store.ClassPlain, State: "ok", Tools: []string{"task_create"}, ToolInfo: []store.MCPTool{{Name: "task_create"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMCPRules("planner", map[string]string{"task_create": PolicyAsk}, PolicyDeny); err != nil {
		t.Fatal(err)
	}
	if err := e.AddModel(ModelConf{Name: "дом", Type: "openai", BaseURL: "https://llm.example.org/v1", Model: "q", Trusted: true}); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{answers: answers}
	e.setProvider("дом", model)
	id, err := st.CreateChat("Проверка поручений")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetChatModel(id, "дом"); err != nil {
		t.Fatal(err)
	}
	return &mcpChatFix{e: e, st: st, chatID: id, model: model}
}

func TestHarnessConflictingOutcomes(t *testing.T) {
	f := harnessFixture(t, harnessPlan, harnessStep+"\n"+harnessDone)
	f.ask(t, "Создай задачу в Planner")
	f.pass(t)
	a := f.assignment(t)
	if a.State != store.AssignActive || stepStates(a) != "1:todo" {
		t.Fatalf("противоречивый итог закрыл поручение, состояние %s", a.State)
	}
}

func TestHarnessPlainStep(t *testing.T) {
	f := harnessFixture(t, "```sema-plan\nцель: выбрать имя\n1. Предложить одно имя\n```", "```sema-step:done Пример\n```")
	f.ask(t, "Предложи имя")
	f.pass(t)
	a := f.assignment(t)
	if a.State != store.AssignDone || stepStates(a) != "1:done" || a.Summary != "Пример" {
		t.Fatalf("исправный шаг не завершился, поручение=%s, шаги=%s", a.State, stepStates(a))
	}
}

func TestHarnessSSHPending(t *testing.T) {
	f := harnessFixture(t, harnessPlan, harnessDone)
	f.ask(t, "Создай задачу в Planner")
	if _, err := f.st.AddSSHPending(&store.SSHPending{Host: "server.example.org", Cmd: "date", ChatID: f.chatID}); err != nil {
		t.Fatal(err)
	}
	f.ask(t, "Что со статусом?")
	if a := f.assignment(t); a.State != store.AssignActive || stepStates(a) != "1:todo" {
		t.Fatalf("ожидающая согласия команда не остановила закрытие, состояние %s", a.State)
	}
}

func TestHarnessPaused(t *testing.T) {
	f := harnessFixture(t, harnessPlan, harnessDone)
	f.ask(t, "Создай задачу в Planner")
	a := f.assignment(t)
	a.State = store.AssignPaused
	if err := f.st.SaveAssignment(a); err != nil {
		t.Fatal(err)
	}
	f.ask(t, "Что со статусом?")
	if a = f.assignment(t); a.State != store.AssignPaused || stepStates(a) != "1:todo" {
		t.Fatalf("ответ закрыл поручение на паузе, состояние %s", a.State)
	}
}

func TestHarnessTrackerApprovalIsSeparate(t *testing.T) {
	f := harnessFixture(t, "```sema-plan\nцель: выбрать имя\n1. Предложить одно имя\n```", "```sema-done:Пример\n```")
	if err := f.st.SetSetting(assignTrackerKey, "planner"); err != nil {
		t.Fatal(err)
	}
	f.ask(t, "Предложи имя")
	if a := f.assignment(t); a.TrackerPending == 0 {
		t.Fatal("нет отдельной карточки трекера")
	}
	f.pass(t)
	if a := f.assignment(t); a.State != store.AssignDone || a.Summary != "Пример" {
		t.Fatalf("зеркало трекера помешало закрыть поручение, состояние %s", a.State)
	}
}

// Отдельная карточка ждёт владельца. Отсутствие итога в этом случае
// не расходует попытки шага даже при самом коротком лимите.
func TestHarnessPendingDoesNotConsumeAttempt(t *testing.T) {
	f := harnessFixture(t, harnessPlan, harnessWrite)
	if err := f.st.SetSetting(assignStepTurnsKey, "1"); err != nil {
		t.Fatal(err)
	}
	f.ask(t, "Создай задачу в Planner")
	f.pass(t)
	if a := f.assignment(t); a.State != store.AssignActive || a.StepTries != 0 || !f.e.waitingForHuman(f.chatID) {
		t.Fatalf("ожидание засчитали попыткой, состояние=%s, попыток=%d", a.State, a.StepTries)
	}
}

func TestHarnessPendingTelegram(t *testing.T) {
	f := harnessFixture(t, harnessPlan, harnessDone)
	f.ask(t, "Создай задачу в Planner")
	if _, err := f.st.AddTGOutbox(&store.TGOutbox{ChatID: 23, SemaChat: f.chatID, Text: "Пример"}); err != nil {
		t.Fatal(err)
	}
	f.pass(t)
	if got := len(f.model.Prompts()); got != 1 {
		t.Errorf("пока ждём, модели дали лишний ход, всего %d", got)
	}
	f.ask(t, "Что со статусом?")
	if a := f.assignment(t); a.State != store.AssignActive || stepStates(a) != "1:todo" {
		t.Fatalf("черновик ждал решения, а поручение завершилось, состояние %s", a.State)
	}
}

func TestHarnessRepeatedFailure(t *testing.T) {
	invalid := "Готово.\n```sema-mcp:planner\n{invalid}\n```\n" + harnessStep
	f := harnessFixture(t, harnessPlan, invalid, invalid)
	f.ask(t, "Создай задачу в Planner")
	f.pass(t)
	if got := len(f.model.Prompts()); got != 3 {
		t.Fatalf("повтор не воспроизведён, обращений %d", got)
	}
	if a := f.assignment(t); a.State != store.AssignActive || strings.Contains(f.lastAnswer(t), "Готово.") {
		t.Fatalf("после повтора ошибки статус=%s, ответ=%q", a.State, f.lastAnswer(t))
	}
}
