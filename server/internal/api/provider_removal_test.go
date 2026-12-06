package api

import (
	"net/http"
	"path/filepath"
	"slices"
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
