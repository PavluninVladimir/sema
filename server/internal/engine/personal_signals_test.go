package engine

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestSignalRoutes(t *testing.T) {
	n := &store.Notification{Key: "task-signal:2", Ref: "task-signal:push:3"}
	if !signalChannel(n, "web") || signalChannel(n, "mac") || signalChannel(n, "module:external") || !signalDevice(n, 3) || signalDevice(n, 1) {
		t.Fatal("ошибка маршрута")
	}
	n.Ref = "task-signal:system:0"
	if !signalChannel(n, "mac") || signalChannel(n, "web") || signalDevice(n, 3) {
		t.Fatal("ошибка системного канала")
	}
}
func TestSignalTimer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "signals.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Truncate(time.Second).Add(2 * time.Second)
	if err = s.SavePersonalTask(store.PersonalTask{ID: "TEST", Title: "Секрет", NewSignal: &store.PersonalSignal{At: at.Unix(), Mode: "system", Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := &Engine{store: s}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.runSignals(ctx) }()
	defer func() { cancel(); <-done }()
	for time.Now().Before(at.Add(2 * time.Second)) {
		if _, ok := s.OpenNotificationByKey("task-signal:1"); ok {
			delay := time.Since(at)
			if delay < 0 {
				t.Fatal("ранний вызов")
			}
			t.Logf("задержка до обнаружения записи %v", delay)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("сигнал не получен")
}

func TestSignalWallClock(t *testing.T) {
	for _, tc := range []struct {
		name         string
		offset, want time.Duration
	}{
		{"exact", 0, 10*time.Second + 250*time.Millisecond},
		{"resume", 20 * time.Second, time.Second},
		{"clock back", -5 * time.Second, 15*time.Second + 250*time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				deadline := start.UTC().Add(10*time.Second + 250*time.Millisecond)
				clock := func() time.Time {
					if time.Since(start) >= 500*time.Millisecond {
						return time.Now().Add(tc.offset)
					}
					return time.Now()
				}
				waitForSignal(t.Context(), nil, time.Minute, deadline, clock)
				if elapsed := time.Since(start); elapsed != tc.want {
					t.Fatalf("elapsed=%v want=%v", elapsed, tc.want)
				}
			})
		})
	}
}

func TestSignalScheduleChangeInterruptsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		changes := make(chan struct{})
		go func() { time.Sleep(75 * time.Millisecond); close(changes) }()
		waitForSignal(t.Context(), changes, time.Minute, start.UTC().Add(time.Hour), time.Now)
		if got := time.Since(start); got != 75*time.Millisecond {
			t.Fatalf("изменение не разбудило планировщик: %v", got)
		}
	})
}
