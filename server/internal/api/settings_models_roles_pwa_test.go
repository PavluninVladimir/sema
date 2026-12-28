package api

import (
	"database/sql"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

func TestPWAAndDeskServiceRoleAssignments(t *testing.T) {
	s, st := testServer(t)
	user, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "проверка")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := st.AddToken("Токен просмотра", []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []engine.ModelConf{
		{Name: "Векторная", Model: "bge-m3", BaseURL: "http://127.0.0.1:19092/v1"},
		{Name: "Рисует", Model: "flux-2", BaseURL: "http://127.0.0.1:19092/v1"},
		{Name: "Облачный вектор", Model: "bge-m3", BaseURL: "https://provider.invalid/v1"},
	} {
		model.Type = "openai"
		if err := s.eng.AddModel(model); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.eng.SetProviderKey(engine.FalProvider, "тестовый ключ"); err != nil {
		t.Fatal(err)
	}
	pwaURL := "/ui?screen=" + url.QueryEscape(modelsScreen)
	pwa := func() string {
		t.Helper()
		view := serve(s, asBrowser(http.MethodGet, pwaURL, "", user))
		if view.Code != http.StatusOK {
			t.Fatalf("экран PWA: HTTP %d", view.Code)
		}
		return view.Body.String()
	}
	body := pwa()
	for _, token := range []string{
		`data-role-preferences="role-Распознавание речи"`, `data-role-preferences="role-Чтение картинок"`,
		`data-role-preferences="embed-model"`, `data-role-preferences="image-model"`,
		`data-role-confirm="При смене модели или сервера`,
		"choose_vector_connection", "choose_image_connection", "toggle_embed_trust",
		"set_default_spare", "set_decision_model",
		"save_speech_language", "save_speech_outside", "save_speech_files",
		"save_ocr_engine", "save_no_text", "pick_image_model", "save_image_mode",
	} {
		if n := strings.Count(body, token); n != 1 {
			t.Errorf("%q в PWA: найдено %d, нужна одна команда", token, n)
		}
	}
	for _, token := range []string{"save_vision_model", "save_embed_model", "тестовый ключ"} {
		if strings.Contains(body, token) {
			t.Errorf("лишний элемент в PWA: %q", token)
		}
	}

	desk, err := s.buildScreenForPhone(modelsScreen, "", "", 50, false, false, deskLayout, asPrefetch())
	if err != nil {
		t.Fatal(err)
	}
	chosen := map[string]string{}
	walkAll(desk.Components, func(row Component) {
		for _, cell := range row.Cells {
			if sel := cell.Select; sel != nil && slices.Contains([]string{"choose_vector_connection", "choose_image_connection"}, sel.Action.Action) {
				for _, value := range sel.Options {
					if modelName(value) == "Облачный вектор" {
						t.Errorf("облачный вектор в %s", sel.Action.Action)
					}
					if modelName(value) == "Векторная" || modelName(value) == "Рисует" {
						if !strings.Contains(body, value) {
							t.Errorf("Модель %q из Desk отсутствует в PWA", value)
						}
						chosen[sel.Action.Action] = value
					}
				}
			}
		}
	})
	for action, param := range map[string]string{"choose_vector_connection": "model", "choose_image_connection": "value"} {
		value := chosen[action]
		if value == "" {
			t.Fatalf("%s отсутствует на Desk", action)
		}
		form := url.Values{"screen": {modelsScreen}, "action": {action}, param: {value}}
		forbidden := asBrowser(http.MethodPost, "/do", form.Encode(), "")
		forbidden.Header.Set("Authorization", "Bearer "+guest)
		if got := serve(s, forbidden); got.Code != http.StatusForbidden {
			t.Errorf("%s доступно токену просмотра: HTTP %d", action, got.Code)
		}
		save := asBrowser(http.MethodPost, "/do", form.Encode(), user)
		save.Header.Set(saveHeader, "1")
		response := serve(s, save)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"ок":true`) {
			t.Errorf("%s не сохранён с веб-сессией: HTTP %d %s", action, response.Code, response.Body.String())
		}
	}
	if s.eng.VectorConnection() != "Векторная" || s.eng.ImageConnection() != "Рисует" {
		t.Fatal("назначения не сохранены штатными действиями")
	}
}

func TestRoleVisionClearsDiagnosticOnlyAfterSuccessfulChange(t *testing.T) {
	s, st := testServer(t)
	const old = "vision-before"
	const problem = old + "|ошибка OCR"
	if err := s.eng.SetVisionModel(old); err != nil {
		t.Fatal(err)
	}
	run := func(role, model string) error {
		_, err := s.modelsActions(actionRequest{Action: "set_role_model", Target: role, Params: map[string]string{"value": model}})
		return err
	}
	if err := st.SetSetting("vision_state", problem); err != nil {
		t.Fatal(err)
	}
	if err := run(engine.RoleChat, "text"); err != nil {
		t.Fatal(err)
	}
	if err := run(engine.RoleVision, old); err != nil {
		t.Fatal(err)
	}
	if got := st.Setting("vision_state", ""); got != problem {
		t.Fatalf("неизменившаяся роль OCR потеряла диагностику: %q", got)
	}
	db, err := sql.Open("sqlite", filepath.Join(s.eng.DataDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_test_role BEFORE UPDATE ON settings WHEN NEW.key = 'roles.json' BEGIN SELECT RAISE(FAIL, 'test role write'); END`); err != nil {
		t.Fatal(err)
	}
	if err := run(engine.RoleVision, "vision-after"); err == nil || st.Setting("vision_state", "") != problem {
		t.Fatalf("после отклонённой записи роли диагностика исчезла: %v", err)
	}
	if _, err := db.Exec("DROP TRIGGER reject_test_role"); err != nil {
		t.Fatal(err)
	}
	if err := run(engine.RoleVision, "vision-after"); err != nil || st.Setting("vision_state", "unexpected") != "" {
		t.Fatalf("после успешной смены модели диагностика не сброшена: %v", err)
	}
}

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
	if html := ownerView.Body.String(); !strings.Contains(html, `class="role-options-link" aria-label="`+settingsButton+`"`) ||
		strings.Contains(html, `>`+settingsButton+`</button>`) {
		t.Fatal("настройки классификатора должны быть под названием роли, без узкой колонки действий")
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
