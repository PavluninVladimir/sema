package store

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestSourceRouteIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routes.db")
	open := func() *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	const account = "work@example.test"
	check := func(kind string, want bool) {
		t.Helper()
		ok, err := s.CanRunSource(kind, account)
		if err != nil || ok != want {
			t.Fatalf("%s: %v %v", kind, ok, err)
		}
	}
	check("mail", true)
	a := &Agent{Name: "Mac", Fingerprint: "trusted"}
	if err := s.SaveAgent(a); err != nil {
		t.Fatal(err)
	}
	mail := SourceRoute{Kind: "mail", ID: account, Executor: "agent:trusted", Mode: "copy", Fields: []string{"headers"}}
	cal := SourceRoute{Kind: "calendar", ID: account, Executor: "server", Mode: "query"}
	for _, r := range []SourceRoute{mail, cal} {
		if err := s.SetSourceRoute(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	check("mail", false)
	check("calendar", true)
	s.SetSourceDesk(true)
	check("calendar", false)
	if err := s.DeleteAgent(a.Name); err != nil {
		t.Fatal(err)
	}
	check("mail", false)
	if err := s.SetSourceRoute(mail); err == nil {
		t.Fatal("назначение отозванному агенту")
	}
	saved, err := s.SourceRoute("mail", account)
	if err != nil || saved.Executor != mail.Executor || len(saved.Fields) != 1 || saved.Fields[0] != "headers" {
		t.Fatalf("%+v %v", saved, err)
	}
	for _, r := range []SourceRoute{
		{Kind: "mail", ID: account, Executor: "auto", Mode: "query"},
		{Kind: "mail", ID: account, Executor: "local", Mode: "query", Fields: []string{"body"}},
		{Kind: "mail", ID: account, Executor: "local", Mode: "copy", Fields: []string{"password"}},
		{Kind: "calendar", ID: account, Executor: "local", Mode: "copy", Fields: []string{"busy", "events"}},
	} {
		if err := s.SetSourceRoute(r); err == nil {
			t.Fatalf("недопустимый маршрут %+v", r)
		}
	}
	check("mail", false)
	check("calendar", false)
}

func TestSourceRouteStartedTaskCannotMove(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "task.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task := &Task{Kind: "prompt", Title: "Отчёт", Prompt: "Сводка", Once: true, Enabled: true, Schedule: "01.01.2026 12:00"}
	if err = s.CreateRoutedTask(task, "server"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClaimTaskAttempt(task, true); err != nil || !ok {
		t.Fatalf("захват: %v %v", ok, err)
	}
	id := strconv.FormatInt(task.ID, 10)
	if err = s.SetSourceRoute(SourceRoute{Kind: "task", ID: id, Executor: "local"}); err == nil {
		t.Fatal("перенос после захвата")
	}
	if r, err := s.SourceRoute("task", id); err != nil || r.Executor != "server" {
		t.Fatalf("назначение: %+v %v", r, err)
	}
}
