package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

func TestPWARoleClassifierPickerRequiresInteractiveOwner(t *testing.T) {
	s, st := testServer(t)
	user, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := st.AddToken("Токен просмотра", []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.eng.AddModel(engine.ModelConf{Type: "openai", BaseURL: "http://127.0.0.1:19091/v1", Name: "local-example", Model: "local-example", Trusted: true}); err != nil {
		t.Fatal(err)
	}

	const address = "/ui?screen=settings%3Amodels"
	const settingsButton = "Настроить классификатор писем"
	const apiHost = "local-example · API · 127.0.0.1:19091"
	ownerView := serve(s, asBrowser(http.MethodGet, address, "", user))
	if html := ownerView.Body.String(); ownerView.Code != 200 || !strings.Contains(html, settingsButton) || !strings.Contains(html, apiHost) {
		t.Fatalf("владелец не получил выбор и параметры классификатора: HTTP %d, кнопка %t, модель %t", ownerView.Code,
			strings.Contains(html, settingsButton), strings.Contains(html, apiHost))
	}
	limitedView := asBrowser(http.MethodGet, address, "", "")
	limitedView.Header.Set("Authorization", "Bearer "+guest)
	if html := serve(s, limitedView).Body.String(); strings.Contains(html, settingsButton) || strings.Contains(html, apiHost) {
		t.Fatal("режим PWA доступен токену просмотра")
	}
	for _, mode := range []struct {
		name     string
		snapshot bool
		opts     []screenOpt
	}{
		{name: "гость", opts: []screenOpt{asGuest()}},
		{name: "подогрев", opts: []screenOpt{asPrefetch()}},
		{name: "снимок", snapshot: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			opts := append(mode.opts, func(o *screenOptions) { o.pwa = true })
			doc, err := s.buildScreenForPhone(modelsScreen, "", "", 50, false, mode.snapshot, opts...)
			if err != nil {
				t.Fatal(err)
			}
			html, err := web.Render(toScreen(doc))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(html), settingsButton) || strings.Contains(string(html), apiHost) {
				t.Fatal("неинтерактивный экран получил элементы PWA владельца")
			}
		})
	}

	form := url.Values{
		"screen": {modelsScreen},
		"action": {"set_role_model"},
		"target": {engine.RoleFilter},
		"value":  {apiHost},
	}
	post := func(authToken string) *http.Request {
		r := asBrowser(http.MethodPost, "/do", form.Encode(), authToken)
		r.Header.Set("HX-Current-Screen", url.QueryEscape(modelsScreen))
		return r
	}
	forbidden := post("")
	forbidden.Header.Set("Authorization", "Bearer "+guest)
	if got := serve(s, forbidden); got.Code != http.StatusForbidden {
		t.Fatalf("токен просмотра смог изменить роль: HTTP %d", got.Code)
	}
	if got := serve(s, post(user)); got.Code != 200 || s.eng.Role(engine.RoleFilter).Model != "local-example" {
		t.Fatalf("выбор модели владельца не сохранён: HTTP %d", got.Code)
	}
}
