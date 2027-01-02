package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPersonalSignalLifecycle(t *testing.T) {
	s := testStore(t)
	now := time.Now().Truncate(time.Second).Add(time.Hour)
	task := PersonalTask{ID: "ABC", Title: "Личное", NewSignal: &PersonalSignal{At: now.Unix(), Mode: "alarm", Zone: "Europe/Samara"}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SavePersonalTask(task))
	must(s.SavePersonalTask(task))
	check := func(want int64) {
		t.Helper()
		at, err := s.NextSignal(context.Background())
		must(err)
		if at != want {
			t.Fatalf("срок %d, ожидали %d", at, want)
		}
	}
	check(now.Unix())
	_, n, err := s.FireSignal(now.Add(-time.Second))
	must(err)
	if n != nil {
		t.Fatal("ранний сигнал")
	}
	a, n, err := s.FireSignal(now)
	must(err)
	if n == nil || strings.Contains(n.Title, task.Title) {
		t.Fatal(n)
	}
	_, dup, err := s.FireSignal(now)
	must(err)
	if dup != nil {
		t.Fatal("дубль")
	}
	check(now.Add(5 * time.Minute).Unix())
	must(s.SettleSignal(a.ID, now.Unix()+600))
	check(now.Unix() + 600)
	_, n, err = s.FireSignal(now.Add(time.Hour))
	must(err)
	check(now.Add(time.Hour + 5*time.Minute).Unix())
	must(s.SetNotificationState(n.ID, NotifyDone, "test"))
	check(0)
	task.Version = 1
	task.NewSignal.Mode = "push"
	must(s.SavePersonalTask(task))
	task.Version++
	task.Done = true
	task.NewSignal = nil
	must(s.SavePersonalTask(task))
	check(0)
}
func TestPersonalSignalRollback(t *testing.T) {
	s := testStore(t)
	task := PersonalTask{ID: "XYZ", Title: "Секрет", NewSignal: &PersonalSignal{At: 1, Mode: "system", Zone: "UTC"}}
	if s.SavePersonalTask(task) == nil {
		t.Fatal("прошедшее время принято")
	}
	if _, err := s.PersonalTask(task.ID); err == nil {
		t.Fatal("частичное сохранение")
	}
}

func TestNotificationSnoozeMovesTaskSignal(t *testing.T) {
	for _, mode := range []string{"alarm", "system", "push"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			fire := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
			task := PersonalTask{ID: "TEST", Title: "Личное", NewSignal: &PersonalSignal{At: fire.Unix(), Mode: mode, Zone: "UTC"}}
			if err := s.SavePersonalTask(task); err != nil {
				t.Fatal(err)
			}
			a, n, err := s.FireSignal(fire)
			if err != nil || n == nil {
				t.Fatalf("fire: %v, %v", n, err)
			}
			until := fire.Add(time.Hour)
			if err := s.SnoozeNotification(n.ID, until.Format(time.RFC3339)); err != nil {
				t.Fatal(err)
			}
			if got, err := s.NextSignal(t.Context()); err != nil || got != until.Unix() {
				t.Fatalf("next signal=%d, want %d: %v", got, until.Unix(), err)
			}
			if _, ok := s.OpenNotificationByKey(n.Key); ok {
				t.Fatal("отложенный сигнал остался в двух очередях")
			}
			list, err := s.DeskSignals()
			if err != nil || mode == "push" && len(list) != 0 || mode != "push" && (len(list) != 1 || list[0][0] != a.ID || list[0][1] != until.Unix()) {
				t.Fatalf("desk=%v: %v", list, err)
			}
			if _, early, err := s.FireSignal(until.Add(-time.Second)); err != nil || early != nil {
				t.Fatalf("ранний повтор: %v, %v", early, err)
			}
			_, again, err := s.FireSignal(until)
			if err != nil || again == nil || again.ID == n.ID || again.Ref != n.Ref {
				t.Fatalf("повтор %v, %v", again, err)
			}
			if s.SnoozeNotification(n.ID, until.Add(time.Hour).Format(time.RFC3339)) == nil {
				t.Fatal("устаревшая кнопка перенесла новый сигнал")
			}
			if got, ok := s.OpenNotificationByKey(n.Key); !ok || got.ID != again.ID {
				t.Fatal("потерян актуальный сигнал")
			}
		})
	}
}

func TestDeskSignalCountsWithoutGenericBanner(t *testing.T) {
	s := testStore(t)
	id, err := s.PutNotification(&Notification{Key: "request", Title: "Запрос", Source: "core", Level: "warn"})
	if err != nil {
		t.Fatal(err)
	}
	for i, mode := range []string{"system", "push", "alarm"} {
		fire := time.Now().Add(time.Hour)
		task := PersonalTask{ID: "T" + mode, Title: "Личное", NewSignal: &PersonalSignal{At: fire.Unix(), Mode: mode, Zone: "UTC"}}
		if err := s.SavePersonalTask(task); err != nil {
			t.Fatal(err)
		}
		if _, n, err := s.FireSignal(fire); err != nil || n == nil {
			t.Fatalf("fire: %v %v", n, err)
		}
		count, banner, _ := s.DeskAlertSummary(true)
		if count != 2+i || banner != id {
			t.Fatalf("%s: count=%d, banner=%d, expected %d", mode, count, banner, id)
		}
	}
}
