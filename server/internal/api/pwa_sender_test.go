package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"golang.org/x/net/html"
)

func TestPWASenderRequiresOpenedLetterAndOwnerSession(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const (
		account = "Стенд Exchange"
		login   = "reader@example.test"
		from    = "sender@example.test"
		pass    = "local-fiction"
		path    = "/api/pwa/sender"
	)
	office := ewstest.New(login, pass)
	t.Cleanup(office.Close)
	mime := ewstest.Message("letter@example.test", from, login, "Сверка",
		`<strong>Вымышленное письмо</strong><script>alert(1)</script><img src="https://external.invalid/pixel">`)
	office.AddMessage("inbox", strings.Replace(mime, "text/plain", "text/html", 1), false, time.Now())
	var picture bytes.Buffer
	check(png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 12, 12))))
	var directoryCalls atomic.Int32
	directory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		_ = r.Body.Close()
		query := string(raw)
		var reply string
		switch {
		case strings.Contains(query, "<m:ResolveNames"):
			reply = `<ResolveNamesResponse><ResponseMessages><ResolveNamesResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><ResolutionSet><Resolution><Mailbox><EmailAddress>sender@example.test</EmailAddress></Mailbox><Contact><DisplayName>Анна</DisplayName><JobTitle>Архитектор</JobTitle><CompanyName>Проект</CompanyName><Department>Отдел</Department><PhoneNumbers><Entry Key="BusinessPhone">123</Entry><Entry Key="HomePhone">скрытый</Entry></PhoneNumbers></Contact></Resolution></ResolutionSet></ResolveNamesResponseMessage></ResponseMessages></ResolveNamesResponse>`
		case strings.Contains(query, "<m:GetUserPhoto>"):
			reply = `<GetUserPhotoResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><PictureData>` +
				base64.StdEncoding.EncodeToString(picture.Bytes()) + `</PictureData></GetUserPhotoResponseMessage>`
		default:
			r.Body = io.NopCloser(bytes.NewReader(raw))
			office.Config.Handler.ServeHTTP(w, r)
			return
		}
		directoryCalls.Add(1)
		if !strings.Contains(query, from) {
			t.Error("В справочник ушёл другой адрес")
		}
		_, _ = io.WriteString(w, "<Envelope><Body>"+reply+"</Body></Envelope>")
	}))
	t.Cleanup(directory.Close)
	check(st.SaveAccounts([]*store.Account{{Name: account, Email: login, Kind: store.AccountKindEWS,
		EWSURL: directory.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: login, Password: pass}}))
	owner, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	check(err)
	key := senderKey(deskMailboxKey(account, s.eng.DeskMailConfig(account)), from)
	read := func(screen string) *httptest.ResponseRecorder {
		return serve(s, asBrowser("GET", "/ui?screen="+url.QueryEscape(screen), "", owner))
	}
	folder := mailClientScreen + "folder~" + clientPosition(engine.MailPosition{Account: account, Folder: "INBOX"})
	folderPage := read(folder)
	if folderPage.Code != 200 {
		t.Fatal("Папка не открылась", folderPage.Code)
	}
	hasSender := func(letter *httptest.ResponseRecorder) bool {
		html := letter.Body.String()
		return strings.Count(html, "data-sender-key=") == 1 &&
			strings.Contains(html, `data-sender-key="`+key+`"`) && strings.Contains(html, "data-sender-exchange")
	}
	if strings.Contains(folderPage.Body.String(), "data-sender-key") {
		t.Fatal("Ключ доступен до открытия письма")
	}
	screen := pwaSenderTestLetterLink(t, folderPage.Body)
	frame := folderMessagePath + strings.TrimPrefix(screen, mailClientScreen+"letter~")
	if r := serve(s, asBrowser("GET", frame, "", owner)); r.Code != 404 {
		t.Fatal("тело доступно до открытия письма", r.Code)
	}
	body := func(op, address, sender string) string {
		raw, err := json.Marshal(map[string]string{"op": op, "screen": address, "query": sender})
		check(err)
		return string(raw)
	}
	post := func(raw, session string, change func(*http.Request)) *httptest.ResponseRecorder {
		r := asBrowser("POST", path, raw, session)
		r.Header.Set("Content-Type", "application/json")
		if change != nil {
			change(r)
		}
		return serve(s, r)
	}
	contact := body("sender_contact", screen, key)
	if before := post(contact, owner, nil); before.Code != 200 || strings.TrimSpace(before.Body.String()) != "{}" || directoryCalls.Load() != 0 {
		t.Fatal("Справочник открылся до письма", before.Code)
	}
	if letter := read(screen); letter.Code != 200 || !hasSender(letter) || !strings.Contains(letter.Body.String(), "Сверка") ||
		!strings.Contains(letter.Body.String(), "iframe class=\"mail-frame\"") || strings.Contains(letter.Body.String(), "<strong>Вымышленное") {
		t.Fatal("Письмо не открылось через веб-сессию", letter.Code)
	}
	if r := serve(s, asBrowser("GET", frame, "", "")); r.Code == 200 {
		t.Fatal("тело стало доступно без сессии")
	}
	cross := asBrowser("GET", frame, "", owner)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	if r := serve(s, cross); r.Code == 200 {
		t.Fatal("сторонний сайт получил тело письма")
	}
	htmlFrame := serve(s, asBrowser("GET", frame, "", owner))
	policy := htmlFrame.Header().Get("Content-Security-Policy")
	if htmlFrame.Code != 200 || !strings.Contains(htmlFrame.Body.String(), "<strong>Вымышленное письмо</strong>") ||
		strings.Contains(htmlFrame.Body.String(), "<script") || strings.Contains(htmlFrame.Body.String(), "external.invalid") ||
		!strings.Contains(policy, "sandbox ") || !strings.Contains(policy, "script-src 'none'") || !strings.Contains(policy, "img-src data:") ||
		htmlFrame.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("нарушена изоляция HTML письма: HTTP %d, CSP %s", htmlFrame.Code, policy)
	}
	token, err := st.AddToken("Токен", []string{"all"})
	check(err)
	for _, tt := range []struct {
		name, raw, session string
		change             func(*http.Request)
		want               int
	}{
		{"анонимный", contact, "", nil, 401},
		{"локальный без сессии", contact, "", func(r *http.Request) { r.RemoteAddr = "127.0.0.1:4567" }, 403},
		{"токен с правом всё", contact, "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }, 403},
		{"токен сессии как bearer", contact, "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+owner) }, 403},
		{"чужой сайт", contact, owner, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"без HX", contact, owner, func(r *http.Request) { r.Header.Del("HX-Request") }, 403},
		{"не JSON", contact, owner, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{"произвольная команда", body("reply", screen, key), owner, nil, 400},
		{"папка без письма", body("sender_contact", folder, key), owner, nil, 400},
		{"адрес вместо ключа", body("sender_contact", screen, from), owner, nil, 400},
		{"неизвестное поле", strings.TrimSuffix(contact, "}") + `,"account":"чужой"}`, owner, nil, 400},
		{"второе поле запроса", strings.TrimSuffix(contact, "}") + `,"op":"sender_photo"}`, owner, nil, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := post(tt.raw, tt.session, tt.change)
			if r.Code != tt.want || directoryCalls.Load() != 0 {
				t.Fatalf("HTTP %d вместо %d, обращений к справочнику %d", r.Code, tt.want, directoryCalls.Load())
			}
		})
	}
	if wrong := post(body("sender_contact", screen, "unknown"), owner, nil); wrong.Code != 200 || strings.TrimSpace(wrong.Body.String()) != "{}" || directoryCalls.Load() != 0 {
		t.Fatal("Чужой ключ открыл карточку", wrong.Code)
	}
	result := post(contact, owner, nil)
	var answer deskAnswer
	check(json.Unmarshal(result.Body.Bytes(), &answer))
	if result.Code != 200 || result.Header().Get("Cache-Control") != "no-store" || answer.Contact == nil ||
		answer.Contact.Name != "Анна" || answer.Contact.Job != "Архитектор" || answer.Contact.Department != "Отдел" ||
		answer.Contact.Company != "Проект" || answer.Contact.Phone != "123" ||
		strings.Contains(result.Body.String(), "скрытый") || answer.Photo != "" || directoryCalls.Load() != 1 {
		t.Fatal("Неверная карточка Exchange", result.Code, answer, directoryCalls.Load())
	}
	result = post(body("sender_photo", screen, key), owner, nil)
	answer = deskAnswer{}
	check(json.Unmarshal(result.Body.Bytes(), &answer))
	jpg, err := base64.StdEncoding.DecodeString(answer.Photo)
	check(err)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	check(err)
	if result.Code != 200 || result.Header().Get("Cache-Control") != "no-store" || cfg.Width != 12 || cfg.Height != 12 ||
		answer.Contact != nil || directoryCalls.Load() != 2 {
		t.Fatal("Фото не прошло перекодирование JPEG", result.Code, cfg, directoryCalls.Load())
	}
	archive := &store.Message{Account: account, MessageID: "<archive@example.test>", UID: 7,
		FromAddr: from, Subject: "Архивная сверка", Date: time.Now(), Status: store.StatusInboxOK, Direction: "in"}
	check(st.InsertMessage(archive))
	wrongAccount := deskLetterAddress(0, archive.ID, "другой ящик")
	if wrong := post(body("sender_contact", wrongAccount, key), owner, nil); wrong.Code != 200 ||
		strings.TrimSpace(wrong.Body.String()) != "{}" || directoryCalls.Load() != 2 {
		t.Fatal("Письмо из другого ящика открыло карточку", wrong.Code)
	}
	address := deskLetterAddress(0, archive.ID, account)
	if letter := read(address); letter.Code != 200 || !hasSender(letter) || !strings.Contains(letter.Body.String(), "Архивная сверка") {
		t.Fatal("Архивное письмо не открылось через веб-сессию", letter.Code)
	}
	result = post(body("sender_contact", address, key), owner, nil)
	answer = deskAnswer{}
	check(json.Unmarshal(result.Body.Bytes(), &answer))
	if result.Code != 200 || answer.Contact == nil || answer.Contact.Name != "Анна" || directoryCalls.Load() != 3 {
		t.Fatal("Карточка архивного письма недоступна", result.Code, directoryCalls.Load())
	}
	check(st.DeleteSession(store.HashSecret(owner)))
	if revoked := post(contact, owner, nil); revoked.Code != 401 || directoryCalls.Load() != 3 {
		t.Fatal("Отозванная сессия всё ещё читает карточку", revoked.Code)
	}
}

func pwaSenderTestLetterLink(t *testing.T, r io.Reader) string {
	t.Helper()
	nodes := html.NewTokenizer(r)
	for nodes.Next() != html.ErrorToken {
		for _, attr := range nodes.Token().Attr {
			if attr.Key != "hx-get" {
				continue
			}
			link, err := url.Parse(attr.Val)
			if err == nil {
				if screen := link.Query().Get("screen"); strings.HasPrefix(screen, mailClientScreen+"letter~") {
					return screen
				}
			}
		}
	}
	t.Fatal("В папке нет ссылки на письмо")
	return ""
}
