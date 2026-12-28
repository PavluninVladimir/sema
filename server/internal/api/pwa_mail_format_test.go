package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWAMailFormatAndMailboxSignature(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const (
		work = "Работа"
		home = "Дом"
		id   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	)
	check(st.SetSetting(auth.SettingLocalOpen, "false"))
	check(st.SaveAccounts([]*store.Account{
		{Name: work, Email: "work@example.test", Host: "127.0.0.1", Port: 1},
		{Name: home, Email: "home@example.test", Host: "127.0.0.1", Port: 1},
	}))
	s.dropMenu()
	check(s.saveDeskSignatures(work, `{"new":1,"reply":2,"items":[{"name":"Рабочая","text":"Анна"},{"name":"Ответ","text":"Коллегам"}]}`))
	var logo bytes.Buffer
	check(png.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	const firstLine = "Анна Иванова\r\n"
	homeBook, err := json.Marshal(signatureBook{New: 1, Reply: 1, Items: []mail.Signature{{
		Name: "Личная", Text: firstLine + "Отдел", Logo: base64.StdEncoding.EncodeToString(logo.Bytes()),
		Format: fmt.Sprintf(`{"runs":[{"start":0,"end":8,"mask":2},{"start":%d,"end":%d,"mask":1}]}`, len(firstLine), len(firstLine+"Отдел")),
	}}})
	check(err)
	check(s.saveDeskSignatures(home, string(homeBook)))
	workSignature, workText := s.signatureBook(work).pick(true)
	homeSignature, homeText := s.signatureBook(home).pick(true)
	homeText = strings.ReplaceAll(homeText, "\r\n", "\n")
	owner, _ := makeSession(t, s, st)
	guest, err := st.AddToken("Гость", []string{"ui", "actions"})
	check(err)
	admin, err := st.AddToken("Программа", []string{"all"})
	check(err)
	newScreen := "mail-client:new~" + work
	path := "/ui?screen=" + url.QueryEscape(newScreen)
	if r := serve(s, asBrowser(http.MethodGet, path, "", owner)); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), workText) {
		t.Fatal("владелец не получил подпись выбранного ящика", r.Code)
	}
	for _, kind := range []string{"new", "live-reply", "forward"} {
		desk := Document{desk: true, deskLive: true}
		pwa := Document{pwaLive: true}
		initial := store.MailDraft{Account: work, Content: store.MailDraftContent{Text: "\n\n> Исходное письмо"}}
		check(s.buildClientCompose(&desk, initial, kind))
		check(s.buildClientCompose(&pwa, initial, kind))
		a := desk.Components[len(desk.Components)-1].Fields
		b := pwa.Components[len(pwa.Components)-1].Fields
		if !slices.Equal(a[0].Options, b[0].Options) || !slices.Equal(a[0].Signatures, b[0].Signatures) || a[5].Value != b[5].Value {
			t.Fatalf("Desk и PWA предлагают разные подписи для %s", kind)
		}
	}
	r := asBrowser(http.MethodGet, path, "", "")
	r.Header.Set("Authorization", "Bearer "+admin)
	if w := serve(s, r); strings.Contains(w.Body.String(), workText) || strings.Contains(w.Body.String(), homeText) {
		t.Fatal("токен получил подписи из редактора владельца")
	}

	save := func(action, screen, account, body, format, signature, session, token, site string, rev int64, want int) string {
		t.Helper()
		var payload bytes.Buffer
		writer := multipart.NewWriter(&payload)
		fields := map[string]string{
			"_кнопка": action + "|" + fmt.Sprintf("%s.%d", id, rev), "account": account,
			"subject": "Проверка оформления", "to": "reader@example.test", "body": body,
			"format": format, "signature": signature,
		}
		for key, value := range fields {
			check(writer.WriteField(key, value))
		}
		check(writer.Close())
		r := asBrowser(http.MethodPost, "/do?mail-compose=1", payload.String(), session)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		r.Header.Set("HX-Current-Screen", url.QueryEscape(screen))
		r.Header.Set("Sec-Fetch-Site", site)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := serve(s, r)
		if w.Code != want {
			t.Fatalf("%s: HTTP %d вместо %d, %.300s", action, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	const saveDraft = "mail_draft_save"
	const sameOrigin = "same-origin"
	format := `{"runs":[{"start":0,"end":12,"mask":3}],"size":14,"face":1,"priority":2}`
	workBody := "Привет\n\n" + workText
	save(saveDraft, newScreen, work, workBody, format, workSignature, "", guest, sameOrigin, 0, http.StatusForbidden)
	save(saveDraft, newScreen, work, workBody, format, workSignature, "", admin, sameOrigin, 0, http.StatusForbidden)
	save(saveDraft, newScreen, work, workBody, format, workSignature, owner, "", "cross-site", 0, http.StatusForbidden)
	save(saveDraft, newScreen, work, workBody, `{"runs":[{"start":1,"end":12,"mask":3}]}`, workSignature, owner, "", sameOrigin, 0, http.StatusUnprocessableEntity)
	save(saveDraft, newScreen, home, workBody, format, "", owner, "", sameOrigin, 0, http.StatusUnprocessableEntity)
	saved := save(saveDraft, newScreen, work, workBody, format, workSignature, owner, "", sameOrigin, 0, http.StatusOK)
	_, context, ok := strings.Cut(saved, `id="desk-context"`)
	context, _, _ = strings.Cut(context, "</nav>")
	if !ok || !strings.Contains(context, `hx-get="/ui?screen=mail-client%3Adrafts"`) {
		t.Fatal("из сохранённого черновика нет перехода к списку черновиков")
	}
	read := func() store.MailDraft {
		t.Helper()
		d, err := st.MailDraft(id)
		check(err)
		return d
	}
	draft := read()
	if draft.Revision != 1 || draft.Account != work || draft.Content.Format != format || draft.Content.Signature != workSignature {
		t.Fatal("не сохранились оформление или подпись владельца")
	}
	screen := "mail-client:draft~" + id
	for _, stale := range []string{workSignature, ""} {
		problem := save("mail_draft_send", screen, home, workBody, format, stale, owner, "", sameOrigin, 1, http.StatusUnprocessableEntity)
		if !strings.Contains(problem, "подпись") {
			t.Fatal("чужая подпись отклонена по другой причине", problem)
		}
	}
	if d := read(); d.Revision != 1 || d.Account != work || d.MessageID != "" {
		t.Fatal("отказ изменил сохранённый черновик или запустил отправку")
	}

	newText := "До\nПривет <пример>\n\n" + homeText + "\n\n> Цитата"
	newFormat := `{"runs":[{"start":5,"end":17,"mask":5}],"size":14,"face":1,"priority":2}`
	save(saveDraft, screen, home, strings.ReplaceAll(newText, "\n", "\r\n"), newFormat, homeSignature, owner, "", sameOrigin, 1, http.StatusOK)
	draft = read()
	if draft.Revision != 2 || draft.Content.Text != newText || draft.Content.Format != newFormat || draft.Content.Signature != homeSignature {
		t.Fatal("новая подпись и оформление не прошли запись и повторное чтение")
	}
	rich, priority, err := mail.DraftHTML(draft.Content.Text, draft.Content.Format)
	check(err)
	if !strings.Contains(rich, "<strong><u>Привет</u></strong>") || !strings.Contains(rich, "&lt;пример&gt;") || priority != 2 {
		t.Fatal("оформление не воспроизводится в MIME из безопасных диапазонов")
	}
	outgoing := mail.Message{Text: draft.Content.Text, HTML: rich, From: "home@example.test", To: []string{"reader@example.test"}}
	check(outgoing.ApplySignature(draft.Content.Signature, draft.Content.Format))
	for _, part := range []string{"<em>Анна</em> Иванова", "<strong>Отдел</strong>", "<strong><u>Привет</u></strong>", "cid:signature@sema.local", "<br><br>&gt; Цитата"} {
		if !strings.Contains(outgoing.HTML, part) {
			t.Fatalf("в HTML письма потерялась часть %q", part)
		}
	}
	mime, err := mail.Build(outgoing)
	check(err)
	if !bytes.Contains(mime, []byte("<signature@sema.local>")) || !bytes.Contains(mime, []byte("image/png")) {
		t.Fatal("в MIME потерялся логотип подписи")
	}
	var desk = Document{desk: true, deskLive: true}
	check(s.buildClientCompose(&desk, draft, "draft"))
	fields := desk.Components[len(desk.Components)-1].Fields
	workIndex := slices.Index(fields[0].Options, work)
	if workIndex < 0 || fields[0].Signatures[workIndex] != workSignature || fields[5].Value != newText || fields[7].Value != homeSignature {
		t.Fatal("Desk не получил варианты смены отправителя или изменил черновик при открытии")
	}
	native := actionRequest{Action: "mail_draft_send", Screen: screen, Target: id + ".2", desk: true,
		Params: map[string]string{"account": work, "subject": draft.Subject, "to": draft.Content.To,
			"body": newText, "format": newFormat, "signature": homeSignature}}
	if _, err := s.execute(native); err == nil || !strings.Contains(err.Error(), "подпись") {
		t.Fatalf("Desk может отправить подпись прежнего ящика: %v", err)
	}
	native.Action = saveDraft
	native.Params["body"] = strings.Replace(newText, "\n\n"+homeText, "\n\n"+workText, 1)
	native.Params["signature"] = workSignature
	_, err = s.execute(native)
	check(err)
	if d := read(); d.Revision != 3 || d.Account != work || d.Content.Signature != workSignature || d.Content.Format != newFormat {
		t.Fatal("после явной смены отправителя Desk не сохранил нужную подпись и оформление")
	}
	quoted := forwardedMailDivider + "От: sender@example.test\n\nНеизменяемый оригинал.\n\n" + workText
	personal := "До\nПривет <пример>\n\n"
	save(saveDraft, screen, work, personal+workText+quoted, newFormat, workSignature, owner, "", sameOrigin, 3, http.StatusOK)
	save("mail_draft_send", screen, home, personal+workText+quoted, newFormat, "", owner, "", sameOrigin, 4, http.StatusUnprocessableEntity)
	save(saveDraft, screen, home, personal+homeText+quoted, newFormat, homeSignature, owner, "", sameOrigin, 4, http.StatusOK)
	if d := read(); d.Revision != 5 || d.Content.Signature != homeSignature || d.Content.Text != personal+homeText+quoted {
		t.Fatal("смена подписи потеряла или изменила подпись в пересылаемом оригинале")
	}
}
