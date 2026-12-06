package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestBrowserMailClientDraft(t *testing.T) {
	serversBrowserOnly(t)
	s, st := testServer(t)
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	ctx := serversDesktop(t, server.URL, "inbox")
	waitScreen(t, ctx, "inbox")
	mailClick(t, ctx, `//a[normalize-space(.)='Написать'] | //button[normalize-space(.)='Написать']`)
	waitScreen(t, ctx, mailClientScreen+"new")
	const editor = "form[data-mail-compose]"
	const writeSubject = editor + " input[name=subject]"
	const send = editor + " button[value^=mail_draft_send]"
	const save = editor + " button[value^=mail_draft_save]"
	path := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(path, []byte("содержание"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(editor, chromedp.ByQuery),
		chromedp.SendKeys(writeSubject, "Проверка черновика", chromedp.ByQuery),
		chromedp.SendKeys(editor+" textarea", "Текст для проверки", chromedp.ByQuery),
		chromedp.SetUploadFiles(editor+" input[type=file]", []string{path}, chromedp.ByQuery),
	); err != nil {
		t.Fatal(err)
	}
	mailClick(t, ctx, send)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(editor+" [role=alert]", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	var files int
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('input[type=file]').files.length`, &files)); err != nil || files != 1 {
		t.Fatalf("выбранный файл потерян: %d, %v", files, err)
	}
	mailClick(t, ctx, save)
	mailPoll(t, ctx, "сохранённый черновик", `screenNow().startsWith("mail-client:draft~")`)
	d, err := st.MailDrafts(false, 10)
	if err != nil || len(d) != 1 {
		t.Fatalf("черновики: %v, %v", d, err)
	}
	waitScreen(t, ctx, mailClientScreen+"draft~"+d[0].ID)
	draft, err := st.MailDraft(d[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Subject != "Проверка черновика" || len(draft.Content.Files) != 1 ||
		string(draft.Content.Files[0].Data) != "содержание" ||
		!strings.Contains(draft.Content.Text, "Текст для проверки") {
		t.Fatalf("черновик сохранён частично: %+v", draft)
	}
	mailClick(t, ctx, `//a[@role='tab' and normalize-space(.)='Черновики']`)
	waitScreen(t, ctx, mailClientScreen+"drafts")
	mailClick(t, ctx, `//a[normalize-space(.)='Проверка черновика'] | //a[normalize-space(.)='Открыть']`)
	waitScreen(t, ctx, mailClientScreen+"draft~"+d[0].ID)
}
