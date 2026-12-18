package api

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestMailInboxRow(t *testing.T) {
	m := &store.Message{ID: 42, FromName: strings.Repeat("Длинное имя ", 20), FromAddr: "anna@example.org", Account: "home", Date: time.Date(2026, 12, 17, 10, 42, 0, 0, time.UTC), Subject: "Переезд", Snippet: "  В пятницу\n  или в субботу? "}
	b := toBlock(msgRowIn(m, nil, ""))
	if b.Name != m.FromName || b.Title != m.Subject || b.Caption != "В пятницу или в субботу?" || b.MailTime != "10:42" || b.Meta != "anna@example.org · home" || b.Style != "mail-inbox-row" || b.GoTo != "msg:42" {
		t.Fatalf("Письмо: %+v", b)
	}
	m.Snippet = "  " + m.Subject + "\n"
	if got := msgRowIn(m, nil, "").Caption; got != "" {
		t.Fatalf("фрагмент повторяет тему: %q", got)
	}
	m.Date = time.Time{}
	m.FromName = ""
	m.Subject = ""
	m.Snippet = ""
	b = toBlock(msgRowIn(m, nil, "home"))
	if b.MailTime != "" || b.Meta != "" || b.Caption != "" || b.Name != m.FromAddr || b.Title != "(без темы)" {
		t.Fatalf("Строка без даты и темы: %+v", b)
	}
}
