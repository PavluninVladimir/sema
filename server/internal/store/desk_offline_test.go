package store

import (
	"strings"
	"testing"
	"time"
)

func TestDeskOfflineReplay(t *testing.T) {
	s := searchDB(t)
	if s.SaveDeskObject("a", "mail", time.Hour, "private-text") == nil {
		t.Fatal("unsealed write")
	}
	s.UseSecretBox(mustBox(t))
	for _, key := range []string{"mail", "file", "meeting"} {
		for _, content := range []string{"private-original", "private-latest", "private-latest"} {
			if err := s.SaveDeskObject("a", key, time.Hour, content); err != nil {
				t.Fatal(err)
			}
		}
		var got string
		if s.DeskObject("a", key, &got).IsZero() || got != "private-latest" || !s.DeskObject("b", key, &got).IsZero() {
			t.Fatal(key)
		}
	}
	var n int
	var raw string
	if err := s.db.QueryRow("SELECT count(*),group_concat(payload) FROM desk_offline").Scan(&n, &raw); err != nil || n != 3 || strings.Contains(raw, "private-") {
		t.Fatal(n, err)
	}
	if err := s.ForgetLiveCore("a"); err != nil || s.HasDeskObject("a", "meeting") {
		t.Fatal("письма и встречи остались после удаления ящика", err)
	}
}
