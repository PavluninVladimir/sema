package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestRemoveProviderKeepsOtherConnections(t *testing.T) {
	s, _ := testServer(t)
	provider := engine.ProviderConf{Name: "Тестовый шлюз", Kind: "openai", BaseURL: "https://models.example.test/v1", NeedKey: true}
	if err := s.eng.AddProvider(provider); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"модель A", "модель B"} {
		if err := s.eng.AddModel(engine.ModelConf{Name: name, Type: provider.Kind, BaseURL: provider.BaseURL, Model: name}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.eng.SetProviderKey(provider.Name, "test-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetProviderKey("OpenAI", "another-test-key"); err != nil {
		t.Fatal(err)
	}
	const action = `{"action":"remove_provider","screen":"settings:models@provider:Тестовый шлюз~key","target":"Тестовый шлюз"}`
	if r := doRequest(s, http.MethodPost, "/api/action", action, "192.0.2.5:8080", ""); r.Code == http.StatusOK {
		t.Fatal("запрос без прав удалил провайдера")
	}
	for i := 0; i < 2; i++ {
		if r := doRequest(s, http.MethodPost, "/api/action", action, "127.0.0.1:8080", ""); r.Code != http.StatusOK {
			t.Fatalf("удаление %d: HTTP %d: %s", i+1, r.Code, r.Body)
		}
	}
	eng := s.eng
	if eng.ProviderKey(provider.Name) != "" || eng.ProviderKey("OpenAI") != "another-test-key" {
		t.Fatal("неверное состояние ключей после удаления")
	}
	if _, ok := eng.Provider(provider.Name); ok || !slices.Equal(eng.ProviderNames(), []string{"тестовая"}) {
		t.Fatalf("неверное состояние справочника или моделей: %v", eng.ProviderNames())
	}
	reopened, err := store.Open(filepath.Join(eng.DataDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	conf := &config.Config{Data: eng.DataDir(), KeyEnv: "SEMA_KEY"}
	conf.Files.Dir = filepath.Join(conf.Data, "files")
	restarted, err := engine.New(conf, reopened)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := restarted.Provider(provider.Name); ok || !slices.Equal(restarted.ProviderNames(), []string{"тестовая"}) {
		t.Fatalf("после перезапуска вернулось удалённое подключение: %v", restarted.ProviderNames())
	}
}

func TestManualMailAfterDeletingLastProvider(t *testing.T) {
	s, _ := testServer(t)
	if err := s.eng.RemoveProviderConnection(engine.GroupThisMachine); err != nil {
		t.Fatal(err)
	}
	if mail, model := s.eng.Configured(); !mail || model {
		t.Fatalf("тест ожидает почтовый ящик без модели, получено %v, %v", mail, model)
	}
	for _, screen := range []string{"inbox", "senders", mailClientScreen + "new", mailClientScreen + "drafts", mailClientScreen + "sent"} {
		doc, err := s.buildScreen(screen, "", "", defaultRows)
		if err != nil {
			t.Fatalf("%s: %v", screen, err)
		}
		if doc.Active == "setup" {
			t.Fatalf("%s открыл мастер вместо ручной почты", screen)
		}
	}
}

func TestRemoveMissingProviderModelsFromSettings(t *testing.T) {
	s, _ := testServer(t)
	p := engine.ProviderConf{Name: "Тестовый шлюз", Kind: "openai", BaseURL: "https://models.example.test/v1", NeedKey: true}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.eng.AddProvider(p))
	must(s.eng.SetProviderKey(p.Name, "test-key"))
	must(s.eng.AddModel(engine.ModelConf{Name: "Доступная модель", Type: p.Kind, BaseURL: p.BaseURL, Model: "alive"}))
	must(s.eng.AddModel(engine.ModelConf{Name: "Пропавшая модель", Type: p.Kind, BaseURL: p.BaseURL, Model: "gone"}))
	must(s.eng.SetRoleField(engine.RoleJudge, "model", "Пропавшая модель"))

	screen := providerAddr(p.Name, providerTabKey)
	find := func() Action {
		t.Helper()
		doc, err := s.buildScreen(screen, "", "", defaultRows)
		must(err)
		var walk func([]Component) Action
		walk = func(parts []Component) Action {
			for _, part := range parts {
				for _, list := range [][]Action{part.Actions, part.Menu} {
					for _, a := range list {
						if a.Action == "remove_missing_provider_models" {
							return a
						}
					}
				}
				if a := walk(part.Children); a.Action != "" {
					return a
				}
			}
			return Action{}
		}
		return walk(doc.Components)
	}
	setCatalog := func(ids ...string) {
		t.Helper()
		var rows []engine.CatalogModel
		for _, id := range ids {
			rows = append(rows, engine.CatalogModel{ID: id})
		}
		must(s.eng.RememberCatalog(p.Name, rows))
	}
	send := func(a Action) int {
		t.Helper()
		data, err := json.Marshal(actionRequest{Action: a.Action, Target: a.Target, Screen: screen})
		must(err)
		return doRequest(s, http.MethodPost, "/api/action", string(data), "127.0.0.1:8080", "").Code
	}
	if a := find(); a.Action != "" {
		t.Fatalf("до получения каталога появилась кнопка: %+v", a)
	}
	setCatalog()
	if a := find(); a.Action != "" {
		t.Fatalf("пустой каталог разрешил удаление: %+v", a)
	}
	setCatalog("alive")
	a := find()
	if a.Label != "Удалить пропавшие модели" || a.ConfirmOK != a.Label ||
		!strings.Contains(a.Confirm, "Пропавшая модель") || !strings.Contains(a.Confirm, engine.RoleJudge) ||
		strings.Contains(a.Confirm, "Доступная модель") {
		t.Fatalf("неверное подтверждение: %+v", a)
	}
	setCatalog("alive", "gone")
	if status := send(a); status < 400 || !slices.Contains(s.eng.ProviderNames(), "Пропавшая модель") {
		t.Fatalf("подтверждение устаревшего списка прошло: HTTP %d, модели %v", status, s.eng.ProviderNames())
	}
	setCatalog("alive", "new")
	if status := send(find()); status != http.StatusOK {
		t.Fatalf("удаление: HTTP %d", status)
	}
	if _, ok := s.eng.Provider(p.Name); !ok || s.eng.ProviderKey(p.Name) != "test-key" ||
		!slices.Contains(s.eng.ProviderNames(), "Доступная модель") || !slices.Contains(s.eng.ProviderNames(), "тестовая") ||
		slices.Contains(s.eng.ProviderNames(), "Пропавшая модель") || find().Action != "" {
		t.Fatalf("неверное состояние после удаления: %v", s.eng.ProviderNames())
	}
}
