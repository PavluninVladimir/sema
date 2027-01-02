package api

import (
	"slices"
	"strconv"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestTaskEditorExecutor(t *testing.T) {
	s, st := testServer(t)
	st.SetSourceDesk(true)
	create := actionRequest{Action: "create_task", Params: map[string]string{
		"what": "Маршрут задачи", "when": "01.01.2038 10:00", "executor": "agent:недоверенный",
	}}
	if _, err := s.tasksActions(create); err == nil {
		t.Fatal("принято назначение недоверенному устройству")
	}
	tasks, err := st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(tasks, func(t *store.Task) bool { return t.Title == "Маршрут задачи" }) {
		t.Fatal("ошибка назначения оставила исполняемую задачу")
	}
	create.Params["executor"] = "server"
	if _, err := s.tasksActions(create); err != nil {
		t.Fatal(err)
	}
	tasks, err = st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tasks, func(t *store.Task) bool { return t.Title == "Маршрут задачи" })
	if i < 0 {
		t.Fatal("задача не появилась")
	}
	task := tasks[i]
	id := strconv.FormatInt(task.ID, 10)
	saved, err := st.SourceRoute("task", id)
	if err != nil || saved.Executor != "server" {
		t.Fatalf("назначение не сохранено: %+v, %v", saved, err)
	}
	row, _ := s.taskRow(task, nil, s.buildUsage())
	if !slices.ContainsFunc(row.Badges, func(b Badge) bool { return b.Text == "ждёт назначенного исполнителя" }) ||
		slices.ContainsFunc(row.Actions, func(a Action) bool { return a.Action == "run_task" }) {
		t.Fatalf("строка задачи не показывает ожидание: %+v", row)
	}
	if _, err := s.tasksActions(actionRequest{Action: "edit_task_form", Target: id}); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreen("tasks", "", "", 0)
	if err != nil || doc.Wizard == nil {
		t.Fatalf("нет редактора задачи: %v", err)
	}
	fields := doc.Wizard.Steps[len(doc.Wizard.Steps)-1].Fields
	if !slices.ContainsFunc(fields, func(f Field) bool { return f.Name == "executor" && f.Value == "server" }) ||
		!slices.ContainsFunc(fields, func(f Field) bool { return f.Name == "confirm_executor" }) {
		t.Fatalf("в редакторе нет назначения или подтверждения: %+v", fields)
	}

	edit := actionRequest{Action: "save_task", Target: id, Params: map[string]string{
		"what": "Изменённая задача", "executor": "local",
	}}
	if _, err := s.tasksActions(edit); err == nil {
		t.Fatal("назначение изменилось без подтверждения")
	}
	unmodified, err := st.Task(task.ID)
	if err != nil || unmodified.Title != task.Title {
		t.Fatalf("неподтверждённое сохранение изменило задачу: %+v, %v", unmodified, err)
	}
	edit.Params["confirm_executor"] = "true"
	if _, err := s.tasksActions(edit); err != nil {
		t.Fatal(err)
	}
	saved, err = st.SourceRoute("task", id)
	if err != nil || saved.Executor != "local" {
		t.Fatalf("подтверждённое назначение не сохранилось: %+v, %v", saved, err)
	}
}
