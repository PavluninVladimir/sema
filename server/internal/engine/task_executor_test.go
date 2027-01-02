package engine

import (
	"strconv"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestTaskWaitsForAssignedServer(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	st.SetSourceDesk(true)
	scriptID, err := st.CreateScript("Проверка", "return 42;")
	if err != nil {
		t.Fatal(err)
	}
	task := &store.Task{
		Title: "Разовое задание", Schedule: "01.01.2000 12:00", Enabled: true,
		ScriptID: scriptID, Once: true,
	}
	if err := st.CreateRoutedTask(task, "server"); err != nil {
		t.Fatal(err)
	}
	if err := e.RunTaskByID(t.Context(), task.ID); err == nil {
		t.Fatal("ручной запуск разрешён на другом экземпляре")
	}
	e.runTask(t.Context(), task, true)
	state, err := st.Task(task.ID)
	if err != nil || !state.Enabled || state.Attempt != "" || !state.LastRun.IsZero() {
		t.Fatalf("ожидание записалось как запуск: %+v, %v", state, err)
	}
	if ok, err := st.ClaimTaskAttempt(task, true); ok || err != nil {
		t.Fatalf("SQLite выдал запуск другому экземпляру: %v, %v", ok, err)
	}
	st.SetSourceDesk(false)
	e.runTask(t.Context(), task, true)
	state, err = st.Task(task.ID)
	if err != nil || state.Enabled || state.Attempt != store.TaskAttemptFinished || state.LastResult != "42" {
		t.Fatalf("сервер не выполнил своё поручение: %+v, %v", state, err)
	}

	if _, err := e.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	route, err := st.SourceRoute("task", strconv.FormatInt(task.ID, 10))
	if err != nil || route.Executor != "auto" {
		t.Fatalf("назначение удалённой задачи осталось: %+v, %v", route, err)
	}
}
