package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestNotifyDuePassIncludesVaultReplacement(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	box, err := secret.New("fixture vault key")
	if err != nil {
		t.Fatal(err)
	}
	st.UseSecretBox(box)
	const privateTitle = "fixture entry title"
	if _, err := st.AddPersonalItem(store.PersonalItem{
		Title: privateTitle, Kind: "note", ReplaceBy: time.Now().AddDate(0, 0, 7).Format(time.DateOnly),
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		e.notifyDuePass(t.Context())
	}
	notifications, err := st.Notifications(true, 20)
	if err != nil {
		t.Fatal(err)
	}
	var reminders int
	for _, n := range notifications {
		if strings.Contains(n.Title+n.Summary, privateTitle) {
			t.Fatal("notification exposes the vault record title")
		}
		if n.Title == "Замена записи хранилища" {
			reminders++
		}
	}
	if reminders != 1 {
		t.Fatalf("got %d replacement notifications, want 1", reminders)
	}
}
