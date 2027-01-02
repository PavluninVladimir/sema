package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProfileMailReviewListsUnpinnedMailboxes(t *testing.T) {
	s, st := testServer(t)
	accounts, err := st.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pinned", "linked", "other"} {
		accounts = append(accounts, &store.Account{Name: name, Email: name + "@example.test", Host: "imap.example.test", Port: 993})
	}
	if err = st.SaveAccounts(accounts); err != nil {
		t.Fatal(err)
	}
	if err = st.SaveAgent(&store.Agent{Name: "Рабочий компьютер", Fingerprint: "mail-device", State: store.AgentOK}); err != nil {
		t.Fatal(err)
	}
	if err = st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: "pinned", Executor: "agent:mail-device", Mode: "query"}); err != nil {
		t.Fatal(err)
	}
	info := engine.MailControlInfo{
		Desk: true,
		Peers: []store.ModelPeer{
			{ID: "server-online", Name: "Сервер Сёмы", Online: true},
			{ID: "server-offline", Name: "Другой сервер", Online: false},
		},
		Links: []engine.MailControlLink{{Account: "linked", Peer: "server-online", Fields: []string{"headers"}}},
	}
	review, err := s.profileMailReview(info, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(review) != 2 || review[0].ID != "other" || review[1].ID != "проба" {
		t.Fatalf("проверяемый список включает закреплённый или переданный ящик: %+v", review)
	}
	rows := profileMailTransferRows(info.Peers, "", review)
	if len(rows) != 1 || len(rows[0].Actions) != 1 || rows[0].Actions[0].Label != "Передать почту профиля серверу" {
		t.Fatalf("кнопки передают почту неподключённому серверу или отсутствуют: %+v", rows)
	}
	actions := rows[0].Actions[0].Options
	if len(actions) != 2 || actions[0].Target == actions[1].Target {
		t.Fatalf("подтверждения должны фиксировать разные поля: %+v", actions)
	}
	for _, action := range actions {
		for _, account := range review {
			if !strings.Contains(action.Confirm, account.Email) {
				t.Fatalf("подтверждение не показывает %s: %q", account.Email, action.Confirm)
			}
		}
		if action.Deferrable || !strings.Contains(action.Target, "server-online/") {
			t.Fatalf("передача не привязана к серверу в сети: %+v", action)
		}
	}

	before := profileMailReviewKey("server-online", "", "headers", review)
	review[0].Email = "changed@example.test"
	if got := profileMailReviewKey("server-online", "", "headers", review); got == before {
		t.Fatal("смена ящика не меняет подтверждение")
	}
	if fields := profileMailFields("attachments"); len(fields) != 0 {
		t.Fatal("разрешение на копирование вложений")
	}
}

func TestProfileMailActionRequiresOwnerAndDesk(t *testing.T) {
	s, st := testServer(t)
	token, err := st.AddToken("Токен со всеми правами", []string{"all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		who, remote, token, body string
	}{
		{
			who: "токен с правом всё", remote: "192.0.2.5:8080", token: token,
			body: `{"action":"profile_mail_grant","screen":"settings:devices","target":"проба","params":{"peer":"server","fields":"headers"}}`,
		},
		{
			who: "локальный браузер с подменённым Desk", remote: "127.0.0.1:8080",
			body: `{"action":"profile_mail_transfer_headers","screen":"settings:devices","target":"server/review/","owner":true,"desk":true}`,
		},
	} {
		got := doRequest(s, http.MethodPost, "/api/action", tc.body, tc.remote, tc.token)
		if got.Code != http.StatusForbidden {
			t.Errorf("%s получил код %d: %s", tc.who, got.Code, got.Body.String())
		}
	}
}

func TestProfileMailGrantControlsOnlyForConnectedAccount(t *testing.T) {
	s, st := testServer(t)
	info := engine.MailControlInfo{Peers: []store.ModelPeer{{ID: "desk-pair", Name: "Компьютер", Online: true}}}
	rows := s.profileMailAccount(info, engine.MailControlLink{}, false, "проба", nil)
	if len(rows) != 1 || rows[0].Submit != nil || !strings.Contains(rows[0].Text, "после успешной загрузки") {
		t.Fatalf("разрешение для непроверенного ящика: %+v", rows)
	}
	conf := s.eng.MailConf("проба")
	conf.Connected = "2026-12-29T12:00:00Z"
	if err := st.SaveMailConf("проба", conf); err != nil {
		t.Fatal(err)
	}
	rows = s.profileMailAccount(info, engine.MailControlLink{}, false, "проба", nil)
	if len(rows) != 1 || rows[0].Submit == nil || rows[0].Submit.Action != "profile_mail_grant" {
		t.Fatalf("нет разрешения для проверенного ящика: %+v", rows)
	}
	if got := rows[0].Fields; len(got) != 2 || got[0].Options[1] != "desk-pair" ||
		strings.Join(got[1].Options, "/") != "/headers/body" {
		t.Fatalf("разрешение должно выбирать связанный компьютер и точный состав копии: %+v", got)
	}
}

func TestProfileMailBulkOffersSetupWithoutAgent(t *testing.T) {
	section := profileMailBulk(engine.MailControlInfo{Desk: true}, nil)
	if len(section.Children) != 2 || !strings.Contains(section.Children[0].Text, "Gmail") {
		t.Fatalf("нет подсказки для пустого профиля: %+v", section)
	}
	actions := section.Children[1].Actions
	if len(actions) != 1 || actions[0].Target != fedAddr("1") {
		t.Fatalf("нет перехода в «Другие Сёмы»: %+v", section)
	}
}

func TestProfileMailDeskRoutesServerThroughConfirmedHandoff(t *testing.T) {
	s, st := testServer(t)
	st.SetSourceDesk(true)
	doc := &Document{modelControlLive: true}
	if err := s.buildDevices(doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, section := range doc.Components {
		for _, form := range section.Children {
			if form.ID != "source-route-mail-проба" {
				continue
			}
			found = true
			for _, field := range form.Fields {
				if field.Name == "executor" && strings.Contains(strings.Join(field.Options, "/"), "server") {
					t.Fatal("переключатель загрузчика позволяет обойти передачу через агента")
				}
			}
		}
	}
	if !found {
		t.Fatal("обычная форма маршрута пропала для ящика на этом компьютере")
	}
	if _, err := s.sourceRouteActions(actionRequest{
		Action: "save_source_route", owner: true, desk: true, Screen: devicesScreen, Target: "mail/проба",
		Params: map[string]string{"executor": "server", "mode": "copy", "field.headers": "true", "confirm_executor": "true"},
	}); err == nil {
		t.Fatal("изменение маршрута обошло отдельную передачу")
	}
}
