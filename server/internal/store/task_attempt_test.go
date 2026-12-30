package store

import (
	"path/filepath"
	"testing"
)

func TestTaskAttemptClaimSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	task := &Task{Title: "Разовое поручение", Schedule: "01.01.2000 10:00", Enabled: true}
	if err := st.CreateTask(task); err != nil {
		t.Fatal(err)
	}
	stale := *task
	stale.Schedule = "02.01.2000 10:00"
	if ok, err := st.ClaimTaskAttempt(&stale, true); ok || err != nil {
		t.Fatalf("устаревшее расписание получило право запуска: %v, %v", ok, err)
	}

	type claim struct {
		ok  bool
		err error
	}
	start := make(chan struct{})
	claims := make(chan claim, 2)
	for _, scheduled := range []bool{false, true} {
		go func() {
			<-start
			ok, err := st.ClaimTaskAttempt(task, scheduled)
			claims <- claim{ok, err}
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		res := <-claims
		if res.err != nil {
			t.Fatal(res.err)
		}
		if res.ok {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("право на запуск получили %d попыток", winners)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	interrupted, err := st.Task(task.ID)
	if err != nil || interrupted.Attempt != TaskAttemptStarted || interrupted.Enabled || !interrupted.LastRun.IsZero() {
		t.Fatalf("прерванная попытка потеряна: %+v, %v", interrupted, err)
	}
	if ok, err := st.ClaimTaskAttempt(task, false); ok || err != nil {
		t.Fatalf("прерванная попытка запустилась повторно: %v, %v", ok, err)
	}
}
