package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestClosedClientsOneShotScript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	conf := &config.Config{Data: dir}
	conf.Files.Dir = filepath.Join(dir, "files")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	scriptID, err := st.CreateScript("Проверка", "return 42;")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(conf, st)
	if err != nil {
		t.Fatal(err)
	}
	const title = "Серверное поручение при закрытых клиентах"
	if err := e.CreateScriptTask(scriptID, title, "01.01.2000 12:00"); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.TasksByScript(scriptID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("сервер не сохранил поручение: %+v, %v", tasks, err)
	}
	id := tasks[0].ID
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e, err = New(conf, st)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		e.heartbeat(ctx)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		task, err := st.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Attempt == store.TaskAttemptFinished && !e.TaskRunning(id) {
			if task.Enabled || task.LastRun.IsZero() || task.LastResult != "42" {
				t.Fatalf("неожиданный итог: %+v", task)
			}
			if err := st.SaveScript(scriptID, "Проверка", "return 43;"); err != nil {
				t.Fatal(err)
			}
			e.runTask(ctx, task, false)
			after, err := st.Task(id)
			if err != nil || !after.LastRun.Equal(task.LastRun) || after.LastResult != task.LastResult {
				t.Fatalf("повтор изменил сохранённый итог: %+v, %v", after, err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("планировщик не сохранил итог: %+v", task)
		case <-ticker.C:
		}
	}
}
