package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews/ewstest"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const ewsBox = "ivanov@corp.example"

func ewsEngine(t *testing.T) (*Engine, *store.Store, *ewstest.Server) {
	t.Helper()
	e, st := newTestEngine(t, "", nil)
	srv := ewstest.New(`CORP\ivanov`, "верный-пароль")
	t.Cleanup(srv.Close)
	srv.AddMessage("inbox", ewstest.Message("w1@corp", "Пётр <petr@corp.example>", ewsBox, "Отчёт", "текст"), false,
		time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	if err := e.AddEWSAccount(ewsBox, `CORP\ivanov`, "верный-пароль", srv.URL(), store.EWSAuthBasic, store.PurposeWork); err != nil {
		t.Fatalf("ящик Exchange не завёлся: %v", err)
	}
	return e, st, srv
}

func TestEWSAccountAddsAndDialsThroughGateway(t *testing.T) {
	e, st, srv := ewsEngine(t)
	c := e.MailConf(ewsBox)
	if c.Auth != store.AuthEWS || c.EWSURL != srv.URL() || c.Username != `CORP\ivanov` || !c.IsWork() {
		t.Fatalf("настройки ящика: %+v", c)
	}
	list, _ := st.Accounts()
	if len(list) != 1 || list[0].Kind != store.AccountKindEWS || list[0].Login != `CORP\ivanov` {
		t.Fatalf("ящик в списке: %+v", list)
	}
	acct, ok := e.accountByName(ewsBox)
	if !ok {
		t.Fatal("ящика нет среди Accounts()")
	}
	sess, err := e.dialAccount(acct)
	if err != nil {
		t.Fatalf("задача почты не вошла: %v", err)
	}
	got, err := sess.FetchInbox()
	sess.Close()
	if err != nil || len(got) != 1 || got[0].Subject != "Отчёт" {
		t.Fatalf("«Входящие» через переходник: %+v, %v", got, err)
	}
	// номера письма легли в базу: следующий сеанс видит тот же номер
	_, items, err := st.EWSFolderLoad(ewsBox, srv.FolderID("inbox"))
	if err != nil || len(items) != 1 || items[0].UID != 1 || strings.Trim(items[0].MessageID, "<>") != "w1@corp" {
		t.Fatalf("номера в базе: %+v, %v", items, err)
	}
	msg, _ := e.ConnectMailbox(context.Background(), ewsBox)
	if !strings.Contains(msg, "вход выполнен") {
		t.Fatalf("проверка подключения: %q", msg)
	}
	if c := e.MailConf(ewsBox); c.Junk != "Нежелательная почта" {
		t.Errorf("папка спама из SPECIAL-USE: %q", c.Junk)
	}
}

func TestEWSRefusalStopsWorkersUntilHumanAsks(t *testing.T) {
	e, st, srv := ewsEngine(t)
	// пароль в домене сменили, а у Сёмы старый
	srv.Password = "новый-пароль"
	acct, _ := e.accountByName(ewsBox)
	if _, err := e.dialAccount(acct); !errors.Is(err, ews.ErrLoginRefused) {
		t.Fatalf("старый пароль: %v", err)
	}
	if srv.Refusals() != 1 {
		t.Fatalf("отказов: %d", srv.Refusals())
	}
	c := e.MailConf(ewsBox)
	if c.LoginRefused == "" || c.LastErr == "" {
		t.Fatalf("отказ не запомнен: %+v", c)
	}
	if _, open := st.OpenNotificationByKey(mailLoginKey(ewsBox)); !open {
		t.Fatal("нет уведомления об отказе")
	}
	// память процесса забыта (как после перезапуска Сёмы), а отказ — нет
	ews.Forget(ewsFingerprint(mustAcct(t, e)))
	for i := 0; i < 10; i++ {
		if _, err := e.dialAccount(acct); !errors.Is(err, ews.ErrLoginRefused) {
			t.Fatalf("повтор задачей: %v", err)
		}
	}
	if err := e.sendFrom(ewsBox, ewsBox, []string{"petr@corp.example"}, []byte("Subject: x\r\n\r\ny")); !errors.Is(err, ews.ErrLoginRefused) {
		t.Fatalf("отправка после отказа: %v", err)
	}
	if srv.Refusals() != 1 {
		t.Fatalf("задачи почты стучались старым паролем: отказов %d — так домен блокирует учётку", srv.Refusals())
	}
	// человек нажал «Проверить подключение» — одна попытка, и отказ снова запомнен
	if _, err := e.ConnectMailbox(context.Background(), ewsBox); err == nil {
		t.Fatal("проверка со старым паролем прошла")
	}
	if srv.Refusals() != 2 {
		t.Fatalf("проверка по кнопке — ровно одна попытка: отказов %d", srv.Refusals())
	}
	if _, err := e.dialAccount(acct); !errors.Is(err, ews.ErrLoginRefused) || srv.Refusals() != 2 {
		t.Fatalf("после проверки по кнопке задачи снова стучатся: %v, отказов %d", err, srv.Refusals())
	}
	// новый пароль на вкладке «Подключение» — вход идёт сам, остановка снята
	c = e.MailConf(ewsBox)
	c.Password = "новый-пароль"
	if err := e.SaveMailConf(ewsBox, c); err != nil {
		t.Fatal(err)
	}
	sess, err := e.dialAccount(acct)
	if err != nil {
		t.Fatalf("с новым паролем: %v", err)
	}
	sess.Close()
	if c := e.MailConf(ewsBox); c.LoginRefused != "" {
		t.Error("остановка входа не снята после удачного входа")
	}
	if _, open := st.OpenNotificationByKey(mailLoginKey(ewsBox)); open {
		t.Error("уведомление об отказе не закрылось")
	}
}

func mustAcct(t *testing.T, e *Engine) config.Mail {
	t.Helper()
	a, _ := e.mailAccount(ewsBox)
	return a
}

func TestEWSSendWithoutSMTP(t *testing.T) {
	e, _, srv := ewsEngine(t)
	if ok, why := e.SendReady(ewsBox); !ok {
		t.Fatalf("ящик Exchange без SMTP должен уметь отправлять: %s", why)
	}
	raw, err := mail.Build(mail.Message{From: ewsBox, To: []string{"petr@corp.example"}, Subject: "Ответ", Text: "готово", Date: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sendFrom(ewsBox, ewsBox, []string{"petr@corp.example", "boss@corp.example"}, raw); err != nil {
		t.Fatalf("отправка через EWS: %v", err)
	}
	sent := srv.Sent()
	if len(sent) != 1 || !strings.Contains(string(sent[0]), "To: petr@corp.example") {
		t.Fatalf("отправленное: %q", sent)
	}
	// адресат конверта без заголовка уходит скрытой копией, а не пропадает
	if bcc := srv.SentBcc(); len(bcc) != 1 || len(bcc[0]) != 1 || bcc[0][0] != "boss@corp.example" {
		t.Fatalf("скрытые адресаты: %v", bcc)
	}
	if n := len(srv.InFolder("sentitems")); n != 1 {
		t.Errorf("копию в «Отправленные» кладёт Exchange: %d", n)
	}
}

func TestEWSRemoveForgetsNumbers(t *testing.T) {
	e, st, srv := ewsEngine(t)
	acct, _ := e.accountByName(ewsBox)
	sess, err := e.dialAccount(acct)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sess.InboxUIDs(); err != nil {
		t.Fatal(err)
	}
	sess.Close()
	if err := e.RemoveAccount(ewsBox); err != nil {
		t.Fatal(err)
	}
	stt, items, _ := st.EWSFolderLoad(ewsBox, srv.FolderID("inbox"))
	if stt.Validity != 0 || len(items) != 0 {
		t.Fatalf("номера отключённого ящика остались: %+v %d", stt, len(items))
	}
}
