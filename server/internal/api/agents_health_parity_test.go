package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPWAAgentDevelopmentNoteRespectsAccess(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "стенд", "203.0.113.5", "сверка")
	if err != nil {
		t.Fatal(err)
	}
	const note = "Разработка доступна в приложении на Mac"
	agents := "/ui?screen=" + url.QueryEscape(agentsScreen)
	for _, mode := range []string{store.ProfileNormal, store.ProfileLocal, store.ProfileHybrid} {
		t.Run(mode, func(t *testing.T) {
			if err := st.SetProfileMode(mode); err != nil {
				t.Fatal(err)
			}
			owner := serve(s, asBrowser(http.MethodGet, agents, "", session))
			body := owner.Body.String()
			if owner.Code != http.StatusOK || strings.Contains(body, note) != (mode == store.ProfileNormal) {
				t.Fatal("неверная видимость пояснения", owner.Code)
			}
			for _, text := range []string{"Пригласить агента", "Найти настройку", "Тонкая настройка", "Журнал агентов"} {
				if !strings.Contains(body, text) {
					t.Errorf("в разделе агентов нет %q", text)
				}
			}
			if strings.Contains(body, "screen=settings:development") || strings.Contains(body, "screen=settings%3Adevelopment") {
				t.Fatal("пояснение добавило ссылку на локальный каталог")
			}
			desk, err := s.buildScreenForPhone(agentsScreen, "", "", 0, false, false, deskLayout)
			if err != nil {
				t.Fatal(err)
			}
			if len(desk.Panel) != 0 || desk.PanelTitle != "" || desk.ActivePanel != "" {
				t.Fatal("настройки агентов приложении на Mac должны открываться внутри карточки пространства")
			}
			development, err := s.buildScreenForPhone(developmentScreen, "", "", 0, false, false, deskLayout)
			if err != nil {
				t.Fatal(err)
			}
			if development.Screen != developmentScreen || development.ActivePanel != developmentScreen {
				t.Fatalf("Desk потерял экран разработки: %q, раздел %q", development.Screen, development.ActivePanel)
			}
		})
	}
	if err := st.SetProfileMode(store.ProfileNormal); err != nil {
		t.Fatal(err)
	}
	guest := serve(s, asBrowser(http.MethodGet, agents, "", ""))
	if strings.Contains(guest.Body.String(), note) {
		t.Fatal("пояснение доступно без сессии")
	}
	closed := serve(s, asBrowser(http.MethodGet, "/ui?screen="+url.QueryEscape(developmentScreen), "", session))
	if closed.Code < 400 || strings.Contains(closed.Body.String(), "Каталог станции") {
		t.Fatal("веб-сессия открыла локальный каталог", closed.Code)
	}
	req := asBrowser(http.MethodPost, "/api/action", `{"action":"development_role","target":"0/new","params":{"name":"Стенд"}}`, session)
	req.Header.Set("Content-Type", "application/json")
	if r := serve(s, req); r.Code < 400 {
		t.Fatal("веб-сессия изменила локальный каталог", r.Code)
	}
}
