package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWAMailReviewKeepsMailboxAndDoesNotOpenMail(t *testing.T) {
	s, st := testServer(t)
	const account = "Проверяемый ящик"
	const other = "Другой ящик"
	const sender = "repeat@example.test"
	if err := st.SaveAccounts([]*store.Account{{Name: account, Email: "first@example.test"}, {Name: other, Email: "other@example.test"}}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	insert := func(mailbox, subject, status string) *store.Message {
		t.Helper()
		m := &store.Message{Account: mailbox, MessageID: "<" + subject + "@example.test>", Subject: subject,
			FromAddr: sender, FromName: "Вымышленный отправитель", Status: status, Direction: "in", Date: time.Now()}
		if err := st.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	ordinary := insert(account, "Входящее для проверки", store.StatusInboxOK)
	var pending []*store.Message
	for i := 0; i < max(2, s.groupThreshold()); i++ {
		pending = append(pending, insert(account, fmt.Sprintf("Подозрительное %d", i), store.StatusPending))
	}
	foreign := insert(other, "Не из выбранного ящика", store.StatusPending)
	owner, _ := makeSession(t, s, st)
	guest, err := st.AddToken("Гость", []string{"ui", "actions"})
	if err != nil {
		t.Fatal(err)
	}
	address := "inbox@" + account
	path := "/ui?screen=" + url.QueryEscape(address)
	r := asBrowser(http.MethodGet, path, "", owner)
	result := serve(s, r)
	page := result.Body.String()
	if result.Code != http.StatusOK || strings.Count(page, "data-mail-spam-review") != 1 ||
		!strings.Contains(page, `id="middle" class="mail-index"`) || !strings.Contains(page, "Письмо не выбрано") || !strings.Contains(page, "Входящее для проверки") ||
		strings.Contains(page, "Не из выбранного ящика") || strings.Contains(page, `class="letter-heading"`) {
		t.Fatal("письмо открыто без выбора или разбор не соответствует ящику владельца")
	}
	for _, query := range []string{path, path + "&snapshot=1"} {
		request := asBrowser(http.MethodGet, query, "", owner)
		if query == path {
			request = asBrowser(http.MethodGet, query, "", "")
			request.Header.Set("Authorization", "Bearer "+guest)
		}
		if reply := serve(s, request); strings.Contains(reply.Body.String(), "data-mail-spam-review") {
			t.Fatal("живой разбор PWA доступен гостю или снимку")
		}
	}
	form := url.Values{"action": {"confirm_spam_except"}, "screen": {address}, "target": {"$except:" + account}}
	guestWrite := asBrowser(http.MethodPost, "/do", form.Encode(), "")
	guestWrite.Header.Set("Authorization", "Bearer "+guest)
	if reply := serve(s, guestWrite); reply.Code != http.StatusForbidden {
		t.Fatalf("гость подтвердил пакетный спам: HTTP %d", reply.Code)
	}
	doc, err := s.buildScreenForPhone(address, "", "", 0, false, false, s.webViewerOpts(r)...)
	if err != nil || len(doc.Components) != 2 || doc.Components[1].ID != "spam-groups" || doc.ActivePanel != "" {
		t.Fatalf("документ списка: %v", err)
	}
	group := doc.Components[1]
	if group.Actions[0].Target != "$except:"+account || len(group.Children) != 1 {
		t.Fatal("группировка или пакетное действие потеряли ящик")
	}
	row := group.Children[0]
	ids, err := s.messagesByTarget(row.ID)
	if err != nil || len(ids) != len(pending) {
		t.Fatalf("выбор группы: %v, %v", ids, err)
	}
	for _, id := range ids {
		if id == foreign.ID {
			t.Fatal("группа захватила письмо того же отправителя в другом ящике")
		}
	}
	for _, action := range row.Actions {
		if action.Action != "$goto" && action.Target != row.ID {
			t.Fatal("действие группы не ограничено письмами ящика")
		}
	}
	letter := deskLetterAddress(0, ordinary.ID, account)
	for _, opts := range [][]screenOpt{{deskLayout}, s.webViewerOpts(r)} {
		d, err := s.buildScreenForPhone(letter, "", "", 0, false, false, opts...)
		if err != nil || d.ActivePanel != letter {
			t.Fatalf("письмо не открылось по явному запросу: %v", err)
		}
		found := false
		for _, action := range d.ToolbarMenu {
			found = found || action.Label == "К списку писем" && action.Target == address
		}
		if !found {
			t.Fatal("после открытия отсутствует возврат к тому же ящику")
		}
	}
	for _, m := range append(pending, foreign, ordinary) {
		stored, err := st.Message(m.ID)
		if err != nil || stored.Status != m.Status {
			t.Fatalf("чтение изменило состояние письма %d: %v", m.ID, err)
		}
	}
}
