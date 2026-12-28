package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"html"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWASignatureEditorOwnerJourney(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.SetSetting(auth.SettingLocalOpen, "false"))
	const work, home = "Работа", "Дом"
	check(st.SaveAccounts([]*store.Account{
		{Name: work, Email: "work@example.test", Host: "127.0.0.1", Port: 1},
		{Name: home, Email: "home@example.test", Host: "127.0.0.1", Port: 1},
	}))
	s.dropMenu()
	check(s.saveDeskSignatures(home, `{"items":[{"name":"Дом","text":"Семейная подпись"}],"new":1,"reply":0}`))
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест подписей")
	check(err)
	guest, err := st.AddToken("Гость", []string{"ui", "actions"})
	check(err)
	admin, err := st.AddToken("API", []string{"all"})
	check(err)
	var logo bytes.Buffer
	check(png.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 2, 1))))
	book := signatureBook{New: 1, Reply: 2, Items: []mail.Signature{
		{Name: "Отдел", Text: "Рабочая подпись <img src=x onerror=alert(1)>",
			Format: `{"size":12,"face":0,"priority":0,"runs":[{"start":0,"end":4,"mask":1}]}`,
			Logo:   base64.StdEncoding.EncodeToString(logo.Bytes())},
		{Name: "Ответ", Text: "Коллегам"},
	}}
	raw, err := json.Marshal(book)
	check(err)
	screen := entityAddr(mailScreen, work, "signatures")
	path := "/ui?screen=" + url.QueryEscape(screen)
	write := func(action, target, reqScreen, text, session, token, site, query string, prefetch bool) (int, bool, string) {
		t.Helper()
		r := asBrowser(http.MethodPost, "/do"+query, url.Values{
			"action": {action}, "target": {target}, "screen": {reqScreen}, "book": {text},
		}.Encode(), session)
		r.Header.Set(saveHeader, "1")
		r.Header.Set("Sec-Fetch-Site", site)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if prefetch {
			r.Header.Set("X-Sema-Prefetch", "1")
		}
		w := serve(s, r)
		var reply struct {
			OK    bool   `json:"ок"`
			Error string `json:"ошибка"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &reply)
		return w.Code, reply.OK, reply.Error
	}
	if code, ok, reason := write("desk_mail_signature", work, screen, string(raw), owner, "", "same-origin", "", false); code != 200 || !ok {
		t.Fatal("не удалось сохранить книгу", code, reason)
	}
	if stored := s.signatureBook(work); stored.New != 1 || stored.Reply != 2 || len(stored.Items) != 2 || stored.Items[0] != book.Items[0] {
		t.Fatal("данные книги и назначения не восстановились")
	}
	r := serve(s, asBrowser(http.MethodGet, path, "", owner))
	view := r.Body.String()
	match := regexp.MustCompile(`data-signature-book="([^"]*)"`).FindStringSubmatch(view)
	var rendered signatureBook
	if r.Code != 200 || !strings.Contains(view, "data-signature-editor") || !strings.Contains(view, `data-storable="0"`) || len(match) != 2 ||
		json.Unmarshal([]byte(html.UnescapeString(match[1])), &rendered) != nil || len(rendered.Items) != 2 ||
		rendered.Items[0] != book.Items[0] || strings.Contains(view, "<img src=x") || strings.Contains(view, "Семейная подпись") {
		t.Fatal("книга не прошла безопасную загрузку редактора")
	}
	const draftID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	check(st.SaveMailDraft(store.MailDraft{ID: draftID, Account: work, Subject: "Тестовый черновик",
		Content: store.MailDraftContent{Text: "Текст для проверки снимка"}}, ""))
	for _, address := range []string{"mail-client:new~" + work, "mail-client:draft~" + draftID, "mail-client:drafts"} {
		doc := serve(s, asBrowser(http.MethodGet, "/ui?screen="+url.QueryEscape(address), "", owner))
		if doc.Code != 200 || !strings.Contains(doc.Body.String(), `data-storable="0"`) {
			t.Errorf("черновики доступны для офлайн-снимка: %s (%d)", address, doc.Code)
		}
	}
	for _, mode := range []struct {
		name, path, session, token string
		prefetch                   bool
	}{
		{name: "гость", path: path, token: guest},
		{name: "токен с правом всё", path: path, token: admin},
		{name: "снимок", path: path + "&snapshot=1", session: owner},
		{name: "подогрев", path: path, session: owner, prefetch: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			req := asBrowser(http.MethodGet, mode.path, "", mode.session)
			if mode.token != "" {
				req.Header.Set("Authorization", "Bearer "+mode.token)
			}
			if mode.prefetch {
				req.Header.Set("X-Sema-Prefetch", "1")
			}
			body := serve(s, req).Body.String()
			if strings.Contains(body, "data-signature-editor") || strings.Contains(body, "Рабочая подпись") {
				t.Fatal("неинтерактивный режим получил книгу подписей")
			}
		})
	}
	emptyBook := `{"items":[],"new":0,"reply":0}`
	for _, test := range []struct {
		name, action, account, address, session, token, site, query string
		prefetch                                                    bool
	}{
		{"гость", "desk_mail_signature", work, screen, "", guest, "same-origin", "", false},
		{"токен", "desk_mail_signature", work, screen, "", admin, "same-origin", "", false},
		{"чужой сайт", "desk_mail_signature", work, screen, owner, "", "cross-site", "", false},
		{"подогрев", "desk_mail_signature", work, screen, owner, "", "same-origin", "", true},
		{"снимок", "desk_mail_signature", work, screen, owner, "", "same-origin", "?snapshot=1", false},
		{"другой ящик", "desk_mail_signature", home, screen, owner, "", "same-origin", "", false},
		{"другая команда Desk", "desk_mail_sync", work, screen, owner, "", "same-origin", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if code, ok, _ := write(test.action, test.account, test.address, emptyBook, test.session, test.token,
				test.site, test.query, test.prefetch); code == 200 && ok {
				t.Fatal("неразрешённая запись выполнилась")
			}
		})
	}
	invalidBooks := []string{
		`{"items":[{"name":"Отдел","text":"   "}],"new":1}`,
		`{"items":[{"name":"Отдел","text":"Текст"},{"name":"отдел","text":"Второй текст"}],"reply":1}`,
		`{"items":[{"name":"Отдел","text":"Текст","logo":"PHN2Zy8+"}],"new":1}`,
		`{"items":[],"new":1}`,
	}
	for _, invalid := range invalidBooks {
		if code, ok, reason := write("desk_mail_signature", work, screen, invalid, owner, "", "same-origin", "", false); code != 200 || ok || reason == "" {
			t.Fatal("неверные данные не получили ошибку в редакторе", code, ok)
		}
	}
	homeBook := s.signatureBook(home)
	if stored := s.signatureBook(work); len(stored.Items) != 2 || stored.Items[0] != book.Items[0] ||
		len(homeBook.Items) != 1 || homeBook.Items[0].Text != "Семейная подпись" {
		t.Fatal("отклонённая команда изменила подписи")
	}
	if code, ok, reason := write("desk_mail_signature", work, screen, emptyBook, owner, "", "same-origin", "", false); code != 200 || !ok || len(s.signatureBook(work).Items) != 0 {
		t.Fatal("не удалось удалить подписи и их назначения", code, reason)
	}
}
