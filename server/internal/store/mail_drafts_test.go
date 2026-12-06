package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func TestClientDraftReopenAndClaimOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mail.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	draft := MailDraft{ID: "one", Account: "owner", Subject: "Тема",
		Content: MailDraftContent{Text: "Текст", Files: []MailDraftFile{{Name: "hello.txt", Data: []byte("hello")}}}}
	if err := st.SaveMailDraft(draft, ""); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	draft, err = st.MailDraft("one")
	if err != nil || len(draft.Content.Files) != 1 || string(draft.Content.Files[0].Data) != "hello" ||
		draft.Content.Text != "Текст" || draft.Revision != 1 {
		t.Fatalf("восстановление черновика: %+v, %v", draft, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- st.SaveMailDraft(draft, "<same@example.test>") })
	}
	wg.Wait()
	close(results)
	count := 0
	for err := range results {
		if err == nil {
			count++
		} else if !errors.Is(err, ErrMailDraftChanged) {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatalf("зарезервировано попыток SMTP: %d", count)
	}
	if err := st.FinishMailDraft(draft.ID, draft.Revision+1, MailDraftUnknown, "failed after data"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteMailDraft(draft.ID, draft.Revision+1); !errors.Is(err, ErrMailDraftChanged) {
		t.Fatalf("результат неопределённой отправки удалён: %v", err)
	}
	if err := st.SaveMailDraft(draft, "<new@example.test>"); !errors.Is(err, ErrMailDraftChanged) {
		t.Fatalf("повторная отправка неопределённого результата разрешена: %v", err)
	}
}
