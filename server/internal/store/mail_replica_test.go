package store

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMailReplicaIncremental(t *testing.T) {
	source := testStore(t)
	target := testStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	item := &Message{Account: "source", MessageID: "first", Subject: "Subject", FromAddr: "sender@example.org", Date: now, Status: StatusPending, UID: 93, Reason: "local evidence", Snippet: "unselected body"}
	for _, m := range []*Message{item,
		{Account: "other", MessageID: "another", Date: now, Status: StatusInboxOK},
		{Account: "source", MessageID: "out", Direction: "out", Date: now, Status: StatusInboxOK},
	} {
		if err := source.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.SaveBody(item.ID, Body{Text: "initial body"}); err != nil {
		t.Fatal(err)
	}
	fields := []string{"headers"}
	packet, next, err := source.ExportMailReplica("source", fields, "")
	if err != nil || len(packet) == 0 || next == "" {
		t.Fatalf("first page: %d %q %v", len(packet), next, err)
	}
	for range 2 {
		if err := target.ApplyMailReplica("target", fields, packet); err != nil {
			t.Fatal(err)
		}
	}
	m, err := target.MailboxMessage("target", item.MessageID)
	if err != nil || m.Subject != item.Subject || m.UID != 0 || m.Status != StatusInboxOK || m.Reason != "" || m.Snippet != "" {
		t.Fatalf("copied mail = %+v (%v)", m, err)
	}
	if present, err := target.CountMessages(); err != nil || present != 1 {
		t.Fatalf("copied %d (%v)", present, err)
	}
	if b, err := testReplicaBody(target, m.ID); err == nil && b.Text != "" {
		t.Fatal("header copy includes a body")
	}
	if err := target.SetStatus(m.ID, StatusHam, nil); err != nil {
		t.Fatal(err)
	}

	empty, cursor, err := source.ExportMailReplica("source", fields, next)
	if err != nil || len(empty) != 0 || cursor == "" {
		t.Fatalf("empty page: %d %q %v", len(empty), cursor, err)
	}
	fields = []string{"headers", "body"}
	if _, _, err := source.ExportMailReplica("source", fields, cursor); err == nil {
		t.Fatal("cursor reused across field scopes")
	}
	cursor = syncTestMailReplica(t, source, target, fields, "")
	if b, err := testReplicaBody(target, m.ID); err != nil || b.Text != "initial body" {
		t.Fatalf("promoted copy: %+v %v", b, err)
	}

	large := strings.Repeat("Фрагмент <строки> ", 3100)
	if err := source.SaveBody(item.ID, Body{Text: large, HTML: "<p>body</p>"}); err != nil {
		t.Fatal(err)
	}
	cursor = syncTestMailReplica(t, source, target, fields, cursor)
	body, err := testReplicaBody(target, m.ID)
	if err != nil || body.Text != large || body.HTML != "<p>body</p>" {
		t.Fatalf("updated body did not round-trip: %v", err)
	}
	kept, err := target.MailboxMessage("target", item.MessageID)
	if err != nil || kept.Status != StatusHam || kept.ID != m.ID {
		t.Fatalf("local fields changed: %+v (%v)", kept, err)
	}
	found, err := target.IncomingPage("Фрагмент", "target", 0, 10)
	if err != nil || len(found) != 1 || found[0].ID != m.ID {
		t.Fatalf("search = %+v (%v)", found, err)
	}

	second := testStore(t)
	fresh := &Message{Account: "source", MessageID: item.MessageID, Date: now, Status: StatusInboxOK, Subject: "Different server"}
	if err := second.InsertMessage(fresh); err != nil {
		t.Fatal(err)
	}
	if _, _, err := second.ExportMailReplica("source", fields, cursor); err == nil {
		t.Fatal("cursor reused across source databases")
	}
	syncTestMailReplica(t, second, target, fields, "")
	relinked, err := target.MailboxMessage("target", item.MessageID)
	if err != nil || relinked.Subject != fresh.Subject || relinked.ID != m.ID {
		t.Fatalf("mail after relink: %+v (%v)", relinked, err)
	}
	if _, _, err := source.ExportMailReplica("source", []string{"attachments"}, ""); !errors.Is(err, ErrMailReplicaAttachments) {
		t.Fatalf("attachment transfer: %v", err)
	}
}

func syncTestMailReplica(t *testing.T, source, target *Store, fields []string, cursor string) string {
	t.Helper()
	for range 30 {
		packet, next, err := source.ExportMailReplica("source", fields, cursor)
		if err != nil || next == "" {
			t.Fatalf("copy page: %v", err)
		}
		if len(packet) == 0 {
			return next
		}
		if base64.StdEncoding.EncodedLen(len(packet)) > 36*1024 {
			t.Fatal("copy packet exceeded wire limit")
		}
		for range 2 {
			if err := target.ApplyMailReplica("target", fields, packet); err != nil {
				t.Fatal(err)
			}
		}
		cursor = next
	}
	t.Fatal("copy did not reach end")
	return ""
}

func testReplicaBody(s *Store, id int64) (Body, error) {
	bodies, err := s.Bodies([]int64{id})
	return bodies[id], err
}

func TestMailReplicaNewMailAfterEmptyPoll(t *testing.T) {
	source, target := testStore(t), testStore(t)
	fields := []string{"body"}
	cursor := syncTestMailReplica(t, source, target, fields, "")
	message := &Message{Account: "source", MessageID: "<future>", FromAddr: "sender@example.org", Subject: "private header", Date: time.Now(), Status: StatusInboxOK}
	if err := source.InsertMessage(message); err != nil {
		t.Fatal(err)
	}
	if err := source.SaveBody(message.ID, Body{Text: "future body"}); err != nil {
		t.Fatal(err)
	}
	other := *message
	other.ID, other.MessageID, other.Account = 0, "<other>", "other"
	if err := source.InsertMessage(&other); err != nil {
		t.Fatal(err)
	}
	result := syncTestMailReplica(t, source, target, fields, cursor)
	if result == cursor {
		t.Fatal("cursor did not move after new mail")
	}
	m, err := target.MailboxMessage("target", message.MessageID)
	if err != nil || m.FromAddr != "" || m.Subject != "" || m.Snippet != "future body" {
		t.Fatalf("body-only message = %+v (%v)", m, err)
	}
	if present, err := target.CountMessages(); err != nil || present != 1 {
		t.Fatalf("copied %d (%v)", present, err)
	}
}
