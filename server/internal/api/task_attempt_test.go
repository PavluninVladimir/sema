package api

import (
	"slices"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestOneShotTaskStatus(t *testing.T) {
	s, st := testServer(t)
	if _, err := s.tasksActions(actionRequest{Action: "create_task",
		Params: map[string]string{"what": "Разовое поручение", "when": "01.01.2038 10:00"}}); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tasks, func(t *store.Task) bool { return t.Title == "Разовое поручение" })
	if i < 0 || !tasks[i].Once {
		t.Fatalf("сервер не сохранил разовое поручение: %+v", tasks)
	}
	task := tasks[i]
	check := func(want string, canRun bool) {
		t.Helper()
		saved, err := st.Task(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		row, _ := s.taskRow(saved, nil, s.buildUsage())
		if !slices.ContainsFunc(row.Badges, func(b Badge) bool { return b.Text == want }) {
			t.Fatalf("состояние %q отсутствует: %+v", want, row.Badges)
		}
		if got := slices.ContainsFunc(row.Actions, func(a Action) bool { return a.Action == "run_task" }); got != canRun {
			t.Fatalf("состояние %q, доступность запуска %v вместо %v", want, got, canRun)
		}
	}
	check("принято сервером · ждёт запуска", true)
	if ok, err := st.ClaimTaskAttempt(task, false); !ok || err != nil {
		t.Fatalf("начало попытки не сохранилось: %v, %v", ok, err)
	}
	check("итог попытки неизвестен", false)
	if err := st.TaskRan(task.ID, "готово"); err != nil {
		t.Fatal(err)
	}
	check("итог сохранён", false)
}
