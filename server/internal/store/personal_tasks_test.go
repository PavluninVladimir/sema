package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestPersonalTaskLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daily.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	before, err := s.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	work := PersonalTask{ID: "one", Title: "  Забрать заказ  "}
	if err = s.SavePersonalTask(work); err != nil {
		t.Fatal(err)
	}
	if err = s.SavePersonalTask(work); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []PersonalTask{{ID: "two", Title: "  "}, {ID: "two", Title: "Пример", Due: "2026-02-29"}, {ID: "one", Title: "Другое"}} {
		if s.SavePersonalTask(bad) == nil {
			t.Fatal(bad)
		}
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.PersonalTasks(false)
	if err != nil || len(rows) != 1 || rows[0].Title != "Забрать заказ" || rows[0].Due != "" {
		t.Fatal(rows, err)
	}
	current := rows[0]
	current.Due = "2026-12-24"
	current.Done = true
	if err = s.SavePersonalTask(current); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.SavePersonalTask(current), ErrPersonalTaskChanged) || !errors.Is(s.DeletePersonalTask(current.ID, current.Version), ErrPersonalTaskChanged) {
		t.Fatal("устаревшая правка")
	}
	rows, err = s.PersonalTasks(true)
	if err != nil || len(rows) != 1 || rows[0].Due != current.Due {
		t.Fatal(rows, err)
	}
	current = rows[0]
	current.Done = false
	if err = s.SavePersonalTask(current); err != nil {
		t.Fatal(err)
	}
	current, err = s.PersonalTask(current.ID)
	if err != nil || current.Done {
		t.Fatal(current, err)
	}
	if err = s.DeletePersonalTask(current.ID, current.Version); err != nil {
		t.Fatal(err)
	}
	rows, err = s.PersonalTasks(false)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	after, err := s.Tasks()
	if err != nil || len(before) != len(after) {
		t.Fatal("изменились задания планировщика", err)
	}
}
