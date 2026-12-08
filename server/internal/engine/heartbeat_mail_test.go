package engine

import (
	"context"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestScheduledMailDefersWithoutRecordingARun(t *testing.T) {
	for _, worker := range []string{WorkerPoll, WorkerBackfill, WorkerFolders} {
		t.Run(worker, func(t *testing.T) {
			e, st := newTestEngine(t, "test", &fakeProvider{})
			e.conf.Mail.Name = "test"
			e.conf.Mail.Username = "test@example.test"
			e.conf.Mail.IMAPHost = "127.0.0.1"
			task := &store.Task{Title: worker, System: worker, Schedule: "каждые 20 с", Enabled: true}
			if err := st.CreateTask(task); err != nil {
				t.Fatal(err)
			}
			e.mu.Lock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				e.runTask(context.Background(), task, true)
			}()
			select {
			case <-done:
				e.mu.Unlock()
			case <-time.After(time.Second):
				e.mu.Unlock()
				<-done
				t.Fatal("фоновая задача ждёт блокировку внутри запуска")
			}
			saved, err := st.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			runs, err := st.UsageOfConsumer(TaskConsumer(task), 10)
			if err != nil || len(runs) != 0 || !saved.LastRun.IsZero() {
				t.Fatalf("ожидание записано как выполнение: %v, %d запусков, %v", saved.LastRun, len(runs), err)
			}

			e.runTask(context.Background(), saved, true)
			saved, err = st.Task(task.ID)
			if err != nil || saved.LastRun.IsZero() {
				t.Fatalf("готовая задача не выполнилась после освобождения: %+v, %v", saved, err)
			}
		})
	}
}
