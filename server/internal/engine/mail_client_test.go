package engine

import (
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestClientArchivePreservesTriageAndBody(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	existing := &store.Message{Account: "owner", MessageID: "<mail@example.test>", Status: store.StatusPending}
	if err := st.InsertMessage(existing); err != nil {
		t.Fatal(err)
	}
	entry := mail.FolderMessage{
		FolderEntry: mail.FolderEntry{Fetched: mail.Fetched{MessageID: existing.MessageID, UID: 7}},
		Body:        mail.RichBody{Text: "Содержание письма перед переносом"},
	}
	pos := MailPosition{Account: existing.Account, Folder: "INBOX", UID: 7, Validity: 1}
	for range 2 {
		if err := e.preserveClientMail(t.Context(), pos, entry); err != nil {
			t.Fatal(err)
		}
	}
	found, err := st.MailboxMessage(existing.Account, existing.MessageID)
	if err != nil || found.ID != existing.ID || found.Status != store.StatusPending {
		t.Fatalf("обработка спама изменилась: %+v, %v", found, err)
	}
	bodies, err := st.Bodies([]int64{existing.ID})
	if err != nil || bodies[existing.ID].Text != entry.Body.Text {
		t.Fatalf("архив: %+v, %v", bodies, err)
	}
}

func TestClientReplyAllKeepsThreadAndExcludesOwner(t *testing.T) {
	m := &store.Message{MessageID: "<topic@example.test>", FromAddr: "from@example.test",
		ReplyTo: "reply@example.test", To: "me@example.test other@example.test",
		Cc: "OTHER@example.test copy@example.test"}
	var draft store.MailDraft
	setReplyContent(&draft, m, "Me@example.test", "all")
	if draft.Content.To != "reply@example.test, other@example.test" ||
		draft.Content.Cc != "copy@example.test" || draft.Content.InReplyTo != m.MessageID {
		t.Fatalf("ответ всем: %+v", draft.Content)
	}
}
