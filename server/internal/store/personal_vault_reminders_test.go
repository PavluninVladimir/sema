package store

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func TestPersonalVaultReplacementReminders(t *testing.T) {
	st := testStore(t)
	box, err := secret.New("fixture encryption key")
	if err != nil {
		t.Fatal(err)
	}
	st.UseSecretBox(box)
	if err := st.CreatePersonalProject("p", "Fixture Project"); err != nil {
		t.Fatal(err)
	}
	item := PersonalItem{Kind: "note", Title: "hidden-fixture-title", Fields: map[string]string{"note": "hidden-fixture-value"}, ReplaceBy: "2027-01-10"}
	if err := st.AddProjectPersonalItem("p", item); err != nil {
		t.Fatal(err)
	}
	items, err := st.ProjectSecrets("p", true)
	if err != nil || len(items) != 1 {
		t.Fatal("fixture missing", err)
	}
	id := items[0].ID
	run := func(date string, want int) []*Notification {
		t.Helper()
		now, err := time.Parse(time.DateOnly, date)
		if err != nil {
			t.Fatal(err)
		}
		list, err := st.QueuePersonalVaultReminders(now)
		if err != nil || len(list) != want {
			t.Fatalf("day %s: got %d reminders, want %d, error %v", date, len(list), want, err)
		}
		for _, n := range list {
			text := n.Title + n.Summary + n.Key + n.Ref
			if strings.Contains(text, "hidden-fixture") || strings.Contains(text, id) {
				t.Fatal("private details in reminder")
			}
		}
		return list
	}
	run("2027-01-02", 0)
	advance := run("2027-01-04", 1)[0] // missed Jan 3
	run("2027-01-05", 0)
	due := run("2027-01-11", 1)[0] // missed the date
	run("2027-01-12", 0)
	if a, _ := st.Notification(advance.ID); a == nil || a.State != NotifyReplaced || due.Level != "alert" {
		t.Fatal("due reminder should supersede the advance notice")
	}
	updateDate := func(date string) {
		t.Helper()
		record, err := st.PersonalProjectItem("p", id)
		if err != nil {
			t.Fatal(err)
		}
		record.ReplaceBy = date
		if err := st.UpdateProjectPersonalItem("p", id, record.Version, record); err != nil {
			t.Fatal(err)
		}
	}
	updateDate("2027-01-20")
	if n, _ := st.Notification(due.ID); n == nil || n.State != NotifyReplaced {
		t.Fatal("rescheduling left an old open reminder")
	}
	run("2027-01-12", 0)
	run("2027-01-13", 1)
	updateDate("2027-02-10")
	missed := run("2027-02-11", 1)[0]
	if missed.Level != "alert" {
		t.Fatal("missed stages must be represented by one due reminder")
	}
	updateDate("")
	run("2027-02-12", 0)
	if n, _ := st.Notification(missed.ID); n == nil || n.State != NotifyReplaced {
		t.Fatal("clearing the date left a reminder")
	}
}
