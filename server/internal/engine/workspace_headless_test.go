package engine

import (
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Без HTTP-сервера и присоединённых клиентов. Проверяем тот же такт, что
// вызывает heartbeat, с реальным локальным скриптом и временной SQLite.
func TestWorkspaceHeadlessDispatch(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	sid, err := st.CreateScript("Расчёт на стенде", "return 6 * 7;")
	if err != nil {
		t.Fatal(err)
	}
	makeTask := func(enabled bool) int64 {
		t.Helper()
		task := &store.Task{Title: "Расчёт", Kind: "script", Schedule: "каждый час", ScriptID: sid, Enabled: enabled}
		if err := st.CreateTask(task); err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	id, off := makeTask(true), makeTask(false)
	read := func(id int64) *store.Task {
		t.Helper()
		item, err := st.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	e.dispatch(t.Context())
	deadline := time.Now().Add(5 * time.Second)
	for {
		current := read(id)
		if !current.LastRun.IsZero() && !e.TaskRunning(id) {
			if current.LastResult != "42" {
				t.Fatalf("результат задания: %q", current.LastResult)
			}
			if e.taskDue(current, nil, time.Now()) {
				t.Fatal("немедленный повтор задания")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("задача не завершилась")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if e.TaskRunning(off) || !read(off).LastRun.IsZero() {
		t.Fatal("запущено отключённое задание")
	}
	if calls, _, _ := st.ModelCallStat(time.Unix(0, 0)); calls != 0 {
		t.Fatal("локальный расчёт обратился к модели")
	}
}
