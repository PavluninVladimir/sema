package api

import (
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestAccountSyncKeepsConnectionsSeparate(t *testing.T) {
	s, st := testServer(t)
	accounts := []*store.Account{
		{Name: "home", Email: "home@example.test", Host: "imap.gmail.com", Port: 993},
		{Name: "work", Email: "work@example.test", Host: "imap.gmail.com", Port: 993},
		{Name: "imap", Email: "imap@example.test", Host: "imap.example.test", Port: 993},
	}
	if err := st.SaveAccounts(accounts); err != nil {
		t.Fatal(err)
	}
	for i, account := range accounts {
		conf := &store.MailConf{Host: account.Host, Username: account.Email}
		if i == 2 {
			conf.Folders = []string{"INBOX", "Notes"}
		}
		if err := st.SaveMailConf(account.Name, conf); err != nil {
			t.Fatal(err)
		}
		page := entityAddr(mailScreen, account.Name, mailTabSync)
		doc := serverDoc(t, s, page)
		for _, label := range []string{"Письма", "Календарь", "Заметки", "Адресная книга"} {
			if !strings.Contains(dumpScreen(doc), label) {
				t.Fatalf("пункт %q не найден в ящике %q", label, account.Name)
			}
		}
		if i == 2 {
			if !strings.Contains(dumpScreen(doc), "Открыть заметки") ||
				strings.Contains(dumpScreen(doc), "OAuth Client ID") {
				t.Fatalf("обычному IMAP показаны лишние возможности: %s", dumpScreen(doc))
			}
			break
		}
		prefix := store.CalendarSettingsPrefix(account.Name)
		if err := st.SetSecretSetting(prefix+google.CalendarRefreshKey, "test-fixture-"+account.Name); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSetting(prefix+"owner_email", account.Email); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveCalendarCollections(account.Name, []calendar.Collection{
			{ID: "shared", Account: account.Name, Title: account.Name, Writable: true},
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveAddressBook(account.Name, []google.AddressContact{{Name: account.Name + "-contact"}}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.googleCalendarCollections()
	if err != nil || len(list) != 2 || list[0].Key() == list[1].Key() {
		t.Fatalf("общие календари смешались: %+v, %v", list, err)
	}
	home := serverDoc(t, s, accountSyncPage("contacts", "home"))
	if text := dumpScreen(home); !strings.Contains(text, "home-contact") || strings.Contains(text, "work-contact") {
		t.Fatalf("адресная книга смешала ящики: %s", text)
	}
	if err := st.SaveMailConf("home", &store.MailConf{Host: "imap.gmail.com", Username: "other@example.test"}); err != nil {
		t.Fatal(err)
	}
	if s.hasCalendarToken("home") {
		t.Fatal("токен пережил изменение адреса ящика")
	}
}
