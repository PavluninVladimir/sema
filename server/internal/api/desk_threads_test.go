package api

import (
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
)

func TestDeskOnlyReferencesWithinMailbox(t *testing.T) {
	page := []*store.Message{
		{ID: 1, Account: "one", MessageID: "<a@test>", InReplyTo: "<b@test>"},
		{ID: 2, Account: "one", MessageID: "c@test", Refs: "<parent@test>"},
		{ID: 3, Account: "two", MessageID: "d@test", InReplyTo: "<b@test>"},
		{ID: 4, Account: "one", MessageID: "b@test", Refs: "<parent@test>"},
		{ID: 5, Account: "one", Subject: "Согласование"},
		{ID: 6, Account: "one", Subject: "Согласование"},
	}
	groups := deskThreads(page)
	if groups[0] == "" || groups[0] != groups[1] || groups[0] != groups[3] || groups[2] != "" || groups[4] != "" || groups[5] != "" {
		t.Fatal(groups)
	}
}
