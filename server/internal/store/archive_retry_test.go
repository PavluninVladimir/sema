package store

import "testing"

func TestArchiveRetryCursor(t *testing.T) {
	s := testStore(t)
	for _, key := range []string{"old", "recent", "missing", "other"} {
		account := "a"
		if key == "other" {
			account = "b"
		}
		if err := s.InsertMessage(&Message{MessageID: key, Account: account, Snippet: "preview", Status: "inbox_ok"}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.MessagesWithoutBody("a", 2)
	if err != nil || len(first) != 2 || first[0].MessageID != "missing" {
		t.Fatal(first, err)
	}
	if err = s.SaveBody(first[1].ID, Body{Text: "full"}); err != nil {
		t.Fatal(err)
	}
	next, err := s.MessagesWithoutBodyBefore("a", 2, first[1].ID)
	if err != nil || len(next) != 1 || next[0].MessageID != "old" {
		t.Fatal(next, err)
	}
	again, err := s.MessagesWithoutBody("a", 2)
	if err != nil || len(again) != 2 || again[0].MessageID != "missing" {
		t.Fatal(again, err)
	}
}
