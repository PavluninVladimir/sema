package mail

// Сквозные проверки Exchange: настоящий сеанс почты Сёмы → переходник
// mail/ews → поддельный Exchange (ews/ewstest). Ни одна проверка не ходит
// в сеть дальше 127.0.0.1.

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
)

func ewsConf(srv *ewstest.Server, password string) config.Mail {
	return config.Mail{Name: "работа", Auth: config.AuthEWS, EWSURL: srv.URL(), EWSAuth: ews.AuthBasic,
		Username: srv.Login, Password: password}
}

func dialEWS(t *testing.T, srv *ewstest.Server, cache ews.Cache) *Session {
	t.Helper()
	s, err := DialEWS(ewsConf(srv, srv.Password), ews.Options{Cache: cache})
	if err != nil {
		t.Fatalf("вход в поддельный Exchange: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func newExchange(t *testing.T) *ewstest.Server {
	t.Helper()
	srv := ewstest.New(`CORP\ivanov`, "верный-пароль")
	t.Cleanup(srv.Close)
	return srv
}

var t0 = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func TestEWSFoldersAreMailFoldersWithSpecialUse(t *testing.T) {
	srv := newExchange(t)
	srv.AddFolder("inbox", "Счета")
	s := dialEWS(t, srv, nil)
	boxes, err := s.Mailboxes()
	if err != nil {
		t.Fatal(err)
	}
	attrs := map[string][]imap.MailboxAttr{}
	for _, b := range boxes {
		attrs[b.Name] = b.Attrs
	}
	for name, want := range map[string]imap.MailboxAttr{
		"Нежелательная почта": imap.MailboxAttrJunk,
		"Удаленные":           imap.MailboxAttrTrash,
		"Отправленные":        imap.MailboxAttrSent,
		"Черновики":           imap.MailboxAttrDrafts,
		"Исходящие":           imap.MailboxAttrNoSelect,
	} {
		if !slices.Contains(attrs[name], want) {
			t.Errorf("%s: атрибуты %v, нужен %s", name, attrs[name], want)
		}
	}
	if _, ok := attrs["INBOX"]; !ok {
		t.Errorf("нет INBOX среди %v", attrs)
	}
	if _, ok := attrs["INBOX/Счета"]; !ok {
		t.Errorf("вложенная папка «Входящих» должна зваться INBOX/Счета: %v", attrs)
	}
	for _, bad := range []string{"Календарь", "Контакты", "Проблемы синхронизации", "Проблемы синхронизации/Конфликты"} {
		if _, ok := attrs[bad]; ok {
			t.Errorf("%s — не папка писем, в списке её быть не должно", bad)
		}
	}
	if s.JunkFolder() != "Нежелательная почта" {
		t.Errorf("папка спама: %q", s.JunkFolder())
	}
}

func TestEWSInboxEnvelopesAndBodies(t *testing.T) {
	srv := newExchange(t)
	srv.AddMessage("inbox", ewstest.Message("a1@corp", "Пётр <petr@corp.example>", "ivanov@corp.example", "Отчёт за неделю", "Текст отчёта"), false, t0)
	srv.AddMessage("inbox", ewstest.Message("a2@corp", "Мария <maria@corp.example>", "ivanov@corp.example", "Совещание", "В среду в 11"), true, t0.Add(time.Hour))
	s := dialEWS(t, srv, nil)

	got, err := s.FetchInbox()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("писем во «Входящих»: %d, нужно 2", len(got))
	}
	byID := map[string]*Fetched{}
	for _, f := range got {
		byID[strings.Trim(f.MessageID, "<>")] = f
	}
	a1 := byID["a1@corp"]
	if a1 == nil || a1.Subject != "Отчёт за неделю" || a1.FromAddr != "petr@corp.example" || a1.FromName != "Пётр" {
		t.Fatalf("конверт первого письма: %+v", a1)
	}
	if a1.UID != 1 || byID["a2@corp"].UID != 2 {
		t.Errorf("номера по порядку прихода: %d, %d", a1.UID, byID["a2@corp"].UID)
	}
	text, err := s.FetchFullText(a1.UID)
	if err != nil || !strings.Contains(text, "Текст отчёта") {
		t.Errorf("текст письма: %q, %v", text, err)
	}
}

func TestEWSUIDsSurviveReconnect(t *testing.T) {
	srv := newExchange(t)
	srv.AddMessage("inbox", ewstest.Message("b1@corp", "x@corp.example", "y@corp.example", "один", "1"), false, t0)
	srv.AddMessage("inbox", ewstest.Message("b2@corp", "x@corp.example", "y@corp.example", "два", "2"), false, t0.Add(time.Minute))
	cache := ews.NewMemoryCache()

	s1 := dialEWS(t, srv, cache)
	v1, uids1, err := s1.InboxUIDs()
	if err != nil {
		t.Fatal(err)
	}
	s1.Close()

	// между сеансами пришло новое письмо, а человек перенёс одно в спам
	srv.AddMessage("inbox", ewstest.Message("b3@corp", "x@corp.example", "y@corp.example", "три", "3"), false, t0.Add(2*time.Minute))
	first := srv.InFolder("inbox")[0]
	srv.MoveItem(first.ID, "junkemail")
	moved := srv.InFolder("junkemail")[0].ID
	srv.MoveItem(moved, "inbox") // и вернул: у письма снова новый id

	s2 := dialEWS(t, srv, cache)
	v2, uids2, err := s2.InboxUIDs()
	if err != nil {
		t.Fatal(err)
	}
	if v1 != v2 {
		t.Fatalf("поколение номеров сменилось без причины: %d → %d", v1, v2)
	}
	// InboxUIDs отдаёт новые письма первыми
	slices.Sort(uids1)
	slices.Sort(uids2)
	if !slices.Equal(uids1, []imap.UID{1, 2}) {
		t.Fatalf("первый сеанс: %v", uids1)
	}
	// «два» сохранил номер 2; «три» и вернувшийся «один» — новые письма
	// одной пачки и получают 3 и 4 по дате получения. Прежний номер 1
	// вернувшемуся не достаётся: под ним Сёма уже помнит другое письмо.
	if !slices.Equal(uids2, []imap.UID{2, 3, 4}) {
		t.Fatalf("второй сеанс: %v, нужно [2 3 4]", uids2)
	}
	if u, ok := s2.FindUIDByMessageID("INBOX", "b2@corp"); !ok || u != 2 {
		t.Fatalf("«два» сменило номер: %d", u)
	}
	if u, ok := s2.FindUIDByMessageID("INBOX", "b1@corp"); !ok || u <= 2 {
		t.Fatalf("вернувшийся b1 должен получить новый номер: %d, %v", u, ok)
	}
}

func TestEWSMoveToJunkAndBack(t *testing.T) {
	srv := newExchange(t)
	srv.AddMessage("inbox", ewstest.Message("spam1@x", "promo@shop.example", "ivanov@corp.example", "Скидки", "купи"), false, t0)
	s := dialEWS(t, srv, nil)

	ok, err := s.MoveToJunkByID("spam1@x", 0)
	if err != nil || !ok {
		t.Fatalf("перенос в спам: %v, %v", ok, err)
	}
	if n := len(srv.InFolder("inbox")); n != 0 {
		t.Errorf("во «Входящих» осталось %d", n)
	}
	junk := srv.InFolder("junkemail")
	if len(junk) != 1 {
		t.Fatalf("в спаме %d писем", len(junk))
	}
	box, _, found := s.Locate("spam1@x")
	if !found || box != "Нежелательная почта" {
		t.Errorf("Locate после переноса: %q, %v", box, found)
	}
	if ok, err := s.MoveFromJunk("spam1@x"); err != nil || !ok {
		t.Fatalf("возврат из спама: %v, %v", ok, err)
	}
	if n := len(srv.InFolder("inbox")); n != 1 {
		t.Errorf("письмо не вернулось во «Входящие»: %d", n)
	}
}

func TestEWSDeleteIsRecoverable(t *testing.T) {
	srv := newExchange(t)
	srv.AddMessage("junkemail", ewstest.Message("del1@x", "promo@shop.example", "ivanov@corp.example", "Спам", "-"), false, t0)
	s := dialEWS(t, srv, nil)
	if ok, err := s.DeleteFromJunk("del1@x"); err != nil || !ok {
		t.Fatalf("удаление из спама: %v, %v", ok, err)
	}
	if n := len(srv.InFolder("junkemail")); n != 0 {
		t.Fatalf("письмо осталось в спаме")
	}
	// поддельный сервер принимает только SoftDelete: письмо можно вернуть
	// средствами Exchange, жёсткого удаления Сёма не делает
	found := false
	for _, op := range srv.Ops() {
		if op == "DeleteItem" {
			found = true
		}
	}
	if !found {
		t.Fatal("DeleteItem не приходил")
	}
}

func TestEWSSeenAndFlagged(t *testing.T) {
	srv := newExchange(t)
	id := srv.AddMessage("inbox", ewstest.Message("f1@x", "a@corp.example", "b@corp.example", "Флаги", "-"), false, t0)
	s := dialEWS(t, srv, nil)
	if err := s.MarkSeen("INBOX", []imap.UID{1}); err != nil {
		t.Fatal(err)
	}
	if !srv.Item(id).Read {
		t.Fatal("\\Seen не дошёл до Exchange")
	}
	if _, err := s.c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := s.c.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagFlagged}, Silent: true}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if !srv.Item(id).Flagged {
		t.Fatal("\\Flagged не дошёл до Exchange")
	}
	// человек сам открыл другое письмо в Outlook — Сёма видит это при выборе папки
	id2 := srv.AddMessage("inbox", ewstest.Message("f2@x", "a@corp.example", "b@corp.example", "Ещё", "-"), false, t0.Add(time.Minute))
	if n := s.UnseenIn("INBOX"); n != 1 {
		t.Fatalf("непрочитанных: %d, нужно 1", n)
	}
	srv.SetRead(id2, true)
	if n := s.UnseenIn("INBOX"); n != 0 {
		t.Fatalf("после прочтения в Outlook непрочитанных: %d", n)
	}
}

func TestEWSAttachments(t *testing.T) {
	srv := newExchange(t)
	raw := "Message-ID: <att1@x>\r\nFrom: a@corp.example\r\nTo: b@corp.example\r\nSubject: Счёт\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nСчёт во вложении\r\n" +
		"--XX\r\nContent-Type: application/pdf; name=\"schet.pdf\"\r\nContent-Disposition: attachment; filename=\"schet.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--XX--\r\n"
	srv.AddMessage("inbox", raw, false, t0)
	s := dialEWS(t, srv, nil)
	atts, err := s.FetchAttachments(1, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 1 || atts[0].Filename != "schet.pdf" || string(atts[0].Data) != "%PDF-1.4\n" {
		t.Fatalf("вложения: %+v", atts)
	}
	rich, err := s.FetchRich([]uint32{1})
	if err != nil || !strings.Contains(rich[1].Text, "Счёт во вложении") {
		t.Fatalf("тело: %+v, %v", rich, err)
	}
}

func TestEWSAppendGoesToFolder(t *testing.T) {
	srv := newExchange(t)
	s := dialEWS(t, srv, nil)
	msg := []byte(ewstest.Message("d1@x", "ivanov@corp.example", "petr@corp.example", "Черновик", "текст"))
	if _, err := s.ToDrafts(msg); err != nil {
		t.Fatal(err)
	}
	drafts := srv.InFolder("drafts")
	if len(drafts) != 1 || !drafts[0].Draft {
		t.Fatalf("черновик: %+v", drafts)
	}
	if err := s.AppendSentCopy("Отправленные", []byte(ewstest.Message("s1@x", "ivanov@corp.example", "petr@corp.example", "Ушло", "-"))); err != nil {
		t.Fatal(err)
	}
	sent := srv.InFolder("sentitems")
	if len(sent) != 1 || sent[0].Draft || !sent[0].Read {
		t.Fatalf("копия отправленного должна быть прочитанным письмом, не черновиком: %+v", sent)
	}
}

func TestEWSSyncPagesAndFallbacks(t *testing.T) {
	srv := newExchange(t)
	srv.PageSize = 2
	srv.RejectMessageIDInSync = true
	for i, id := range []string{"p1@x", "p2@x", "p3@x", "p4@x", "p5@x"} {
		srv.AddMessage("inbox", ewstest.Message(id, "a@corp.example", "b@corp.example", id, "-"), false, t0.Add(time.Duration(i)*time.Minute))
	}
	cache := ews.NewMemoryCache()
	s := dialEWS(t, srv, cache)
	v1, uids, err := s.InboxUIDs()
	if err != nil {
		t.Fatal(err)
	}
	if len(uids) != 5 {
		t.Fatalf("постранично должны прийти все 5 писем: %v", uids)
	}
	if u, ok := s.FindUIDByMessageID("INBOX", "p4@x"); !ok || u != 4 {
		t.Fatalf("Message-ID через запасной путь: %d, %v", u, ok)
	}
	s.Close()

	// место чтения изменений забыто сервером — номера начинаются заново,
	// с новым поколением, чтобы почтовая часть не перепутала письма
	st, items, _ := cache.LoadFolder("работа", srv.FolderID("inbox"))
	st.Sync = "устаревшее"
	if err := cache.SaveFolder("работа", srv.FolderID("inbox"), st, items, nil); err != nil {
		t.Fatal(err)
	}
	s2 := dialEWS(t, srv, cache)
	v2, uids2, err := s2.InboxUIDs()
	if err != nil {
		t.Fatal(err)
	}
	if v2 == v1 || len(uids2) != 5 {
		t.Fatalf("после сброса: поколение %d → %d, номера %v", v1, v2, uids2)
	}
}

func TestEWSRefusedLoginIsNotRetried(t *testing.T) {
	srv := newExchange(t)
	conf := ewsConf(srv, "старый-пароль")
	_, err := DialEWS(conf, ews.Options{})
	if !errors.Is(err, ews.ErrLoginRefused) {
		t.Fatalf("неверный пароль: %v", err)
	}
	if srv.Refusals() != 1 {
		t.Fatalf("отказов: %d", srv.Refusals())
	}
	for i := 0; i < 5; i++ {
		if _, err := DialEWS(conf, ews.Options{}); !errors.Is(err, ews.ErrLoginRefused) {
			t.Fatalf("повтор: %v", err)
		}
	}
	if srv.Refusals() != 1 {
		t.Fatalf("тот же пароль ушёл на сервер ещё раз: отказов %d — так блокируют доменную учётку", srv.Refusals())
	}
	// новый пароль — новая попытка
	if _, err := DialEWS(ewsConf(srv, srv.Password), ews.Options{}); err != nil {
		t.Fatalf("верный пароль после отказа: %v", err)
	}
	// старый пароль после ews.Forget пробуется снова — один раз
	ews.Forget(ews.Fingerprint(conf.EWSURL, conf.Username, conf.Password))
	_, _ = DialEWS(conf, ews.Options{})
	if srv.Refusals() != 2 {
		t.Fatalf("после Forget отказов: %d, нужно 2", srv.Refusals())
	}
}
