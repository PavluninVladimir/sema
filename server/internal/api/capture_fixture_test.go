package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"html"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

func isCaptureStand(t *testing.T) bool {
	return t.Name() == "TestBrowserUIAuditStand" && os.Getenv("SEMA_UI_AUDIT_FIXTURE") == "capture"
}

// seedCapture заполняет только временный стенд phoneFixtures.
// У длинных строк в проверке переполнения остаются свои данные.
func seedCapture(t *testing.T, s *Server) {
	t.Helper()
	// В снимках оба чата получают новые сообщения после последнего чтения.
	// Отметка чтения и сообщения должны относиться к одному тестовому дню
	// независимо от времени запуска CI и перехода через полночь.
	today := time.Now().UTC()
	readAt := time.Date(today.Year(), today.Month(), today.Day(), 9, 59, 0, 0, time.UTC)
	s.chatReadNow = func() time.Time { return readAt }
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	captureModules(t, s)
	// Одинаковая телеметрия в обоих запусках вне зависимости от нагрузки хоста.
	s.eng.SetHealthProbe(func() (time.Duration, engine.MachineStats, float64) {
		return 25 * time.Second, engine.MachineStats{}, 0.45
	})
	st := s.eng.Store()
	// Имя подключения в макете отличается от имени в тесте длинных строк.
	mcp, ok := st.MCPServer("sing")
	if !ok {
		t.Fatal("в тестовых данных нет подключения sing")
	}
	mcp.Name = "Singularity"
	check(st.SaveMCPServer(mcp))
	check(st.SetMCPRules(mcp.Name, mcp.Rules, mcp.RuleDefault))
	check(st.DeleteMCPServer("sing"))
	const account = "проба"
	const owner = "demo@example.org"
	const anna = "anna@example.org"
	password := rand.Text()
	port := captureIMAP(t, owner, password)
	check(st.SaveAccounts([]*store.Account{{Name: account, Email: owner, Host: "127.0.0.1", Port: port, Password: password}}))
	check(st.SaveMailConf(account, &store.MailConf{Host: "127.0.0.1", Port: port, Username: owner, Folders: []string{"INBOX", "Notes"}}))
	pre := store.CalendarSettingsPrefix(account)
	check(st.SetSecretSetting(pre+google.CalendarRefreshKey, "demo-only"))
	check(st.SetSetting(pre+"owner_email", owner))
	check(st.SaveAddressBook(account, []google.AddressContact{{Name: "Анна", Emails: []string{anna}}, {Name: "Дмитрий", Emails: []string{"dmitry@example.org"}}}))
	check(st.SaveCalendarCollections(account, []calendar.Collection{{ID: "demo", Account: account, Title: "Календарь", Writable: true}}))

	// Ссылки на msg:1 и msg:2 зафиксированы в screens.json. У хранилища нет
	// метода редактирования заголовков уже полученного письма.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.eng.DataDir(), "test.db")+"?mode=rw")
	check(err)
	defer db.Close()

	// В основном чате остаются карточки действий и вложения. Длинные строки
	// для стресс-теста заменяем текстом из макета только в этом разговоре.
	const longWord = "очень-длинное-слово-без-единого-пробела-которое-не-переносится-само-по-себе-никак-совсем"
	_, err = db.Exec(`UPDATE chat_msgs SET content=CASE
   WHEN role='user' AND content=? THEN 'Что в календаре на сегодня?'
   WHEN role='assistant' AND instr(content,'| a |')>0 THEN 'В 17:00 — звонок по переезду. В 18:00 — подтвердить грузчикам.'
   WHEN role='assistant' THEN 'Ночная проверка завершена. Отчёт готов.'
   ELSE replace(replace(content, ?, 'проект'), 'очень-длинное-имя-службы-без-пробелов','demo') END
   WHERE chat_id=?`, longWord+" "+longWord, longWord, primaryChatForChromeTest(t, s))
	check(err)

	now := time.Now()
	check(st.SetSetting("digest.seen", now.UTC().Format(time.RFC3339)))
	check(st.SetSetting("digest.since", now.UTC().AddDate(0, 0, -1).Format("2006-01-02")+"T16:00:00Z"))
	for i, m := range []struct{ id, subject, email, name, body string }{
		{"<a@т>", "Счёт № 12345 за услуги связи и хостинга", "office@example.org", "ООО «Ромашка»", "К оплате 512,30 ₽"},
		{"<b@т>", "Переезд: дата и список мебели", anna, "Анна", "Удобна ли вам пятница? Пришлите, пожалуйста, список мебели."},
	} {
		id := int64(i + 1)
		res, err := db.Exec(`UPDATE messages SET account=?,subject=?,from_addr=?,from_name=?,date=? WHERE id=? AND message_id=?`, account, m.subject, m.email, m.name, time.Date(2026, 12, 17, 16-int(id), 0, 0, 0, time.UTC).Format(time.RFC3339), id, m.id)
		check(err)
		count, err := res.RowsAffected()
		check(err)
		if count != 1 {
			t.Fatalf("данные phoneFixtures изменились, нет msg:%d с Message-ID %s", id, m.id)
		}
		check(st.SaveBody(id, store.Body{Text: m.body, HTML: "<p>" + html.EscapeString(m.body) + "</p>"}))
	}
	for id := int64(3); id <= 6; id++ {
		m, err := st.Message(id)
		check(err)
		check(st.SaveBody(id, store.Body{Text: m.Subject, HTML: "<p>" + html.EscapeString(m.Subject) + "</p>"}))
	}
	// Неделя и месяц в OpenPencil сняты в четверг 17 декабря.
	s.calendarNow = func() time.Time { return time.Date(2026, 12, 17, 11, 20, 0, 0, time.Local) }
	for i, title := range []string{"Звонок по переезду", "Подтвердить грузчикам"} {
		start := time.Date(2026, 12, 17, 17+i, 0, 0, 0, time.Local)
		check(st.SaveCalendarEvent(calendar.Event{ID: []string{"demo0", "demo1"}[i], Calendar: "local", Zone: "Europe/Samara", Title: title, Start: start, End: start.Add(15 * time.Minute)}))
	}
	check(st.SaveMailDraft(store.MailDraft{ID: "sample0", Account: account, Subject: "Re: Переезд: дата и список мебели", Content: store.MailDraftContent{To: anna, Text: "Анна, сколько будет стоить переезд в пятницу?"}}, ""))
	check(st.SaveMailDraft(store.MailDraft{ID: "sample1", Account: account, Subject: "Список мебели", Content: store.MailDraftContent{To: anna, Text: "Стеллаж, стол и два кресла."}}, "<sample@example.org>"))
	check(st.FinishMailDraft("sample1", 1, store.MailDraftSent, ""))
	check(st.SetTaskTitle(1, "Проверка статуса проекта"))
	check(st.SetTaskPrompt(1, "проект проект"))
	check(st.SaveScript(1, "Сводка за неделю", "return 1;"))
	const oldHost = "очень-длинное-имя-сервера-без-пробелов"
	check(st.DeleteHost(oldHost))
	check(st.SaveHost(&store.Host{Name: "Стенд", Addr: "127.0.0.1", Port: 1, User: "root"}))
	check(st.AddHostRule("Стенд", "allow", "journalctl -u demo.service --since today --no-pager"))
	check(st.AddHostRule("Стенд", "ask", "systemctl restart demo.service"))
	check(st.AddHostRule("Стенд", "deny", "rm -rf /var/lib/очень/длинный/путь/без/пробелов/и/переносов/совсем/никаких"))
}

// Экраны 058 и 059 из OpenPencil. Модули выполняются в штатной песочнице,
// данные синтетические. Доступа к сети, порталу школы и секретам у них нет.
func captureModules(t *testing.T, s *Server) {
	t.Helper()
	const rates = `{"name":"rates","title":"Курсы валют","needs":["ui"],
 "screens":[{"id":"rates","title":"Курсы","icon":"dollarsign.circle","build":"ratesScreen"}]}
---
function ratesScreen() {
  const values = [['Евро','89.86 ₽'],['Доллар','83.72 ₽'],['Юань','12.42 ₽']];
  const rows = values.map(([title, amount]) => ({
    type:'row', layout:'wide', subtitle:title, badge:amount, badgeColor:'green',
    caption:'по данным ЦБ, обновляется задачей модуля'
  }));
  return {heading:'Курсы валют', subheading:'Раздел принёс модуль — приложение не пересобиралось',
          components:[{type:'section', title:'Сейчас', children:rows}]};
}`
	const school = `{"name":"netscool","title":"NetSchool","needs":["ui"],
 "screens":[{"id":"settings","title":"Настройки NetSchool","build":"schoolSettings"}]}
---
function schoolSettings() {
  const s = sema.data.get('settings','main') || {};
  return {heading:'NetSchool', components:[
    {type:'form',title:'Портал и профили',fields:[
      {type:'text',name:'portal',label:'Адрес портала',hint:'Например, https://…',value:s.portal || ''},
      {type:'text',name:'school',label:'Название школы',value:s.school || ''},
      {type:'text',name:'schoolId',label:'ID школы (scid)',hint:'Оставьте пустым для поиска по названию',value:s.schoolId || ''},
      {type:'text',name:'profiles',label:'Дети',hint:'Имена через запятую; пусто — все ученики аккаунта',value:s.profiles || ''}],
     submit:{action:'module_action',target:'netscool~saveSettings',label:'Сохранить и проверить'}},
    {type:'text',style:'error',text:'Не удалось войти в NetSchool. Проверьте логин и пароль и повторите проверку.'}
  ]};
}
function saveSettings(p) {
  sema.data.put('settings','main',{portal:p.portal,school:p.school,schoolId:p.schoolId,profiles:p.profiles});
}`
	for _, raw := range []string{rates, school} {
		m, err := engine.ParseModule(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.eng.InstallModule(m); err != nil {
			t.Fatal(err)
		}
		if err = s.eng.EnableModule(m.Name, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCaptureFixture(t *testing.T) {
	// Тестовое доверие TLS существует только внутри отдельного процесса.
	if os.Getenv("SEMA_CAPTURE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCaptureFixture$", "-test.timeout=45s")
		cmd.Env = append(os.Environ(), "SEMA_CAPTURE_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("стенд: %v\n%s", err, out)
		}
		return
	}
	s, _ := phoneFixtures(t)
	seedCapture(t, s)
	pinCaptureDates(t, s)
	if mine, service, total := s.eng.Store().CountSettingsLogView(); mine != 0 || service != 67 || total != 67 {
		t.Errorf("журнал стенда: %d / %d / %d", mine, service, total)
	}
	if code, ok := store.NotFound(s.eng.Store().FileCodes(1)); !ok || code.Field("Искали") != "0.3 с" {
		t.Errorf("время поиска кода: %v", code)
	}
	if got := s.eng.Store().Setting("digest.since", ""); !strings.HasSuffix(got, "T16:00:00Z") {
		t.Errorf("начало дайджеста зависит от запуска: %q", got)
	}
	cards, _ := s.eng.HealthCards()
	found := map[string]string{}
	for _, c := range cards {
		found[c.Key] = c.Value
	}
	if found["server"] != "25 с" || found["machine"] != "" {
		t.Errorf("нестабильные показания стенда: сервер %q, машина %q", found["server"], found["machine"])
	}
	doc, err := s.buildScreen("health", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, item := range doc.Screens {
		if strings.HasPrefix(item.ID, "module:") {
			labels = append(labels, item.Title)
		}
	}
	if strings.Join(labels, ",") != "Курсы,Настройки NetSchool" {
		t.Errorf("порядок разделов в меню: %v", labels)
	}
	for _, screen := range []string{"calendar", "calendar:month"} {
		doc, err := s.buildScreen(screen, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var selected []string
		for _, section := range doc.Components {
			for _, day := range section.Children {
				if day.Style == "today" {
					selected = append(selected, day.ID)
				}
			}
		}
		if strings.Join(selected, ",") != "2026-12-17" {
			t.Errorf("%s: выбранные даты %v", screen, selected)
		}
	}
	bodies, err := s.eng.Store().Bodies([]int64{1, 2, 5, 6})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2, 5, 6} {
		if bodies[id].HTML == "" || bodies[id].Text == "" {
			t.Fatalf("msg:%d не готов к открытию без IMAP", id)
		}
	}
	position := func(folder string) string {
		return clientPosition(engine.MailPosition{Account: "проба", Folder: folder})
	}
	letter := clientPosition(engine.MailPosition{Account: "проба", Folder: "INBOX", UID: 1, Validity: 1})
	for _, tc := range []struct{ screen, marker string }{
		{"mail-client:folders~" + position(""), "Архив"},
		{"mail-client:folder~" + position("INBOX"), "Переезд: дата и список мебели"},
		{"mail-client:folder~" + position("Notes"), "Список мебели"},
		{"mail-client:folder~" + position("Архив"), "В папке нет писем"},
		{"mail-client:letter~" + letter, "Удобна ли вам пятница?"},
		{"mail-client:live-reply~" + letter, "anna@example.org"},
		{"mail-client:live-all~" + letter, "anna@example.org"},
		{"mail-client:live-forward~" + letter, "Переезд: дата и список мебели"},
		{"mail-client:live-forward~" + letter, "17 Dec 2026 15:20:00"},
		{"account-sync:notes~проба", "Список мебели"},
		{"account-sync:note~" + url.QueryEscape("проба") + "~1", "Стеллаж, стол и два кресла."},
		{"module:rates:rates", "89.86 ₽"},
		{"module:netscool:settings", "Не удалось войти в NetSchool"},
		{"chat:1", "Что в календаре на сегодня?"},
		{"msg:1", "Счёт № 12345"},
		{"msg:2", "Удобна ли вам пятница?"},
		{"msg:5", "Системы для аккаунта"},
		{"msg:6", "Welcome to TypeSafe"},
		{"mail-client:reply~2", "anna@example.org"},
		{"mail-client:all~2", "anna@example.org"},
		{"mail-client:forward~2", "Переезд: дата и список мебели"},
		{"mail-client:forward~2", time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC).Local().Format("02 Jan 2006 15:04:05")},
		{"mail-client:drafts", "Re: Переезд: дата и список мебели"},
		{"mail-client:draft~sample0", "Анна, сколько будет стоить переезд в пятницу?"},
		{"mail-client:sent", "Список мебели"},
		{"mail-client:draft~sample1", "Стеллаж, стол и два кресла."},
		{"calendar", "Звонок по переезду"},
		{"calendar:event~demo0", "Звонок по переезду"},
		{"calendar:event~demo1", "Подтвердить грузчикам"},
		{"calendar:from-mail~1", "Счёт № 12345"},
		{"calendar:from-mail~2", "Переезд: дата и список мебели"},
		{"calendar:from-mail~5", "Системы для аккаунта"},
		{"calendar:from-mail~6", "Welcome to TypeSafe"},
		{"settings:servers@Стенд~rules", "journalctl -u demo.service"},
		{"account-sync:contacts~проба", "anna@example.org"},
		{"tasks", "Проверка статуса проекта"},
		{"queue", "0.45 на ядро сейчас"},
		{"scripts", "Сводка за неделю"},
	} {
		t.Run(tc.screen, func(t *testing.T) {
			for _, phone := range []string{"0", "1"} {
				req := httptest.NewRequest(http.MethodGet, "/ui?screen="+url.QueryEscape(tc.screen), nil)
				req.RemoteAddr = "127.0.0.1:12345"
				req.Header.Set("HX-Request", "true")
				req.Header.Set("X-Sema-Phone", phone)
				res := httptest.NewRecorder()
				s.handleWebUI(res, req)
				if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), tc.marker) {
					t.Errorf("телефон %s, HTTP %d, нет %q: %.200s", phone, res.Code, tc.marker, res.Body.String())
				}
			}
		})
	}

	for _, tc := range []struct{ action, title string }{
		{"new_task_form", "Новая задача"},
		{"edit_task_form", "Изменить задачу"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			if _, err := s.tasksActions(actionRequest{Action: tc.action, Target: "1"}); err != nil {
				t.Fatal(err)
			}
			defer s.tasksActions(actionRequest{Action: "close_task_form"})
			doc, err := s.buildScreen("tasks", "", "", 0)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Wizard == nil || doc.Wizard.Title != tc.title {
				t.Errorf("не открылась форма %q", tc.title)
			}
		})
	}
	// Чтение пишет в журнал настроек, поэтому проверяем его последним.
	chats, err := s.eng.Store().Chats()
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range chats {
		if chat.LastAt.IsZero() || chat.IsContainer() {
			continue
		}
		if !s.chatUnread(chat) {
			t.Errorf("стенд: чат %d уже прочитан до первого снимка", chat.ID)
		}
		s.markChatRead(chat.ID)
		if !s.chatUnread(chat) {
			t.Errorf("стенд: сообщение в чате %d должно быть позже тестовой отметки чтения", chat.ID)
		}
	}
}

// captureIMAP запускается только в отдельном процессе стенда или его теста.
// Почтовый клиент проверяет сертификат и IP штатным способом. Системное
// хранилище сертификатов остаётся нетронутым, закрытый ключ живёт в ОЗУ.
func captureIMAP(t *testing.T, owner, password string) int {
	t.Helper()
	if os.Getenv("SEMA_CAPTURE_CHILD") != "1" && (os.Getenv("SEMA_UI_AUDIT_FIXTURE") != "capture" || os.Getenv("SEMA_UI_AUDIT_STAND") == "") {
		t.Fatal("IMAP предназначен только для отдельного процесса capture")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, public, private)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(trusted)
	t.Setenv("GODEBUG", os.Getenv("GODEBUG")+",x509usefallbackroots=1")
	x509.SetFallbackRoots(roots)
	user := imapmemserver.NewUser(owner, password)
	for _, folder := range []string{"INBOX", "Notes", "Архив"} {
		if err := user.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []struct{ folder, id, subject, body string }{
		{"INBOX", "move", "Переезд: дата и список мебели", "Удобна ли вам пятница? Пришлите, пожалуйста, список мебели."},
		{"Notes", "note", "Список мебели", "Список мебели\r\nСтеллаж, стол и два кресла."},
	} {
		at := time.Date(2026, 12, 17, 15, 20, 0, 0, time.UTC)
		raw := strings.Join([]string{
			"From: " + mime.QEncoding.Encode("utf-8", "Анна") + " <anna@example.org>",
			"To: " + owner, "Message-ID: <" + m.id + "@example.org>",
			"Date: " + at.Format(time.RFC1123Z), "Subject: " + mime.QEncoding.Encode("utf-8", m.subject),
			"MIME-Version: 1.0", "Content-Type: text/plain; charset=utf-8", "Content-Transfer-Encoding: 8bit", "", m.body,
		}, "\r\n")
		if _, err := user.Append(m.folder, strings.NewReader(raw), &imap.AppendOptions{Time: at}); err != nil {
			t.Fatal(err)
		}
	}
	memory := imapmemserver.New()
	memory.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return memory.NewSession(), nil, nil
		},
	})
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().(*net.TCPAddr).Port
}

// Даты в изолированной базе стенда. Сохраняем порядок сообщений и уведомлений.
// Время сертификата и рабочие таймеры приложения остаются реальными.
func pinCaptureDates(t *testing.T, s *Server) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.eng.DataDir(), "test.db")+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Листы 049 и 085 задают длительности распознавания двух файлов
	// и 67 служебных записей. Данные подготовки тестовой базы зависят
	// от ОС и запуска фоновых задач. Сохраняем последние 67 записей.
	for i, elapsed := range []string{"0.3 с", "0.0 с"} {
		id := int64(i + 1)
		code, ok := store.NotFound(s.eng.Store().FileCodes(id))
		if !ok {
			t.Fatalf("для тестового файла %d нет результата поиска", id)
		}
		code.Fields = []store.CodeField{{Label: "Искали", Value: elapsed}}
		if err := s.eng.Store().SaveFileCodes(id, []store.FileCode{code}); err != nil {
			t.Fatal(err)
		}
	}
	day := s.chatReadNow().Format("2006-01-02")
	for _, query := range []string{
		"UPDATE chat_msgs SET created_at=datetime(? || ' 10:00:00', '+' || id || ' seconds')",
		"UPDATE chats SET created_at=datetime(? || ' 09:00:00', '+' || id || ' seconds')",
		"UPDATE attachments SET created_at=datetime(? || ' 09:30:00', '+' || id || ' seconds')",
		"UPDATE secrets SET created=? || 'T09:00:00Z'",
		"UPDATE notifications SET created=strftime('%Y-%m-%dT%H:%M:%SZ', ? || ' 10:30:00', '+' || id || ' seconds')",
		"UPDATE notifications SET updated=created",
		"DELETE FROM settings_log WHERE who='' AND id NOT IN (SELECT id FROM settings_log ORDER BY id DESC LIMIT 67)",
	} {
		var args []any
		if strings.Contains(query, "?") {
			args = append(args, day)
		}
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
}
