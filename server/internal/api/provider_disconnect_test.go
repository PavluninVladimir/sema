package api

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func disconnectProviderFixture(t *testing.T, s *Server, modelCount int) string {
	t.Helper()
	p := engine.ProviderConf{Name: "Тестовый шлюз", Kind: "openai", BaseURL: "https://models.example.test/v1", NeedKey: true}
	if err := s.eng.AddProvider(p); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetProviderKey(p.Name, "test-key"); err != nil {
		t.Fatal(err)
	}
	for i := range modelCount {
		id := fmt.Sprintf("fixture-%03d", i)
		if err := s.eng.AddModel(engine.ModelConf{Name: id, Type: p.Kind, BaseURL: p.BaseURL, Model: id}); err != nil {
			t.Fatal(err)
		}
	}
	return p.Name
}

func TestBrowserDisconnectProviderReturnsToList(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	p := disconnectProviderFixture(t, s, 2)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	start := providerAddr(p, providerTabKey)
	ctx := rowsDesktop(t, srv.URL, url.QueryEscape(start))
	waitScreen(t, ctx, start)
	stnClick(t, ctx, `[data-hl="r:danger-remove-models"] button[data-confirm]`)
	stnClick(t, ctx, `dialog#confirm button.primary.danger`)
	waitScreen(t, ctx, modelsScreen+"~"+modelsTabProviders)
}

func TestDisconnectProviderUsesBoundedSQLiteWork(t *testing.T) {
	s, _ := testServer(t)
	p := disconnectProviderFixture(t, s, 412)
	trace := store.TraceSQL()
	start := time.Now()
	removed, err := s.eng.RemoveProviderModels(p)
	elapsed := time.Since(start)
	trace.Stop()
	if err != nil || removed != 412 {
		t.Fatalf("отключено %d моделей: %v", removed, err)
	}
	queries := trace.Stats().N
	t.Logf("412 моделей: %d операций SQLite за %s", queries, elapsed)
	if queries > 30 {
		t.Fatalf("операций SQLite %d, предел не зависит от числа моделей и составляет 30", queries)
	}
}

func TestDisconnectedProviderLeavesListWithKeySaved(t *testing.T) {
	s, _ := testServer(t)
	p := disconnectProviderFixture(t, s, 2)
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "other-key"); err != nil {
		t.Fatal(err)
	}
	screen := modelsScreen + "~" + modelsTabProviders
	rowVisible := func(provider string) bool {
		t.Helper()
		for _, c := range mustDoc(t, s, screen).Components {
			if c.ID == "providers-list" {
				return slices.ContainsFunc(c.Children, func(row Component) bool { return row.ID == "provider-"+provider })
			}
		}
		t.Fatal("потеряли список провайдеров")
		return false
	}
	if !rowVisible(p) {
		t.Fatal("подключённый провайдер отсутствует")
	}
	if _, err := s.modelsActions(actionRequest{Action: "remove_provider_models", Target: p}); err != nil {
		t.Fatal(err)
	}
	if rowVisible(p) {
		t.Fatal("отключённый провайдер остался в списке")
	}
	if len(s.eng.ProviderModelNames(p)) != 0 || s.eng.ProviderKey(p) != "test-key" ||
		!slices.Contains(s.eng.ProviderNamesList(), p) || !rowVisible(engine.TypeSafeProvider) {
		t.Fatal("после отключения потерян сохранённый ключ, возможность подключения или соседний провайдер")
	}
}

func TestProviderWithOnlySavedKeyCanBeHidden(t *testing.T) {
	s, _ := testServer(t)
	p := disconnectProviderFixture(t, s, 0)
	findDisconnect := func() bool {
		t.Helper()
		for _, c := range mustDoc(t, s, providerAddr(p, providerTabKey)).Components {
			if c.ID != "provider-danger" {
				continue
			}
			for _, row := range c.Children {
				if slices.ContainsFunc(row.Actions, func(a Action) bool { return a.Action == "remove_provider_models" && a.ConfirmOK != "" }) {
					return true
				}
			}
		}
		return false
	}
	if !findDisconnect() {
		t.Fatal("у провайдера со старым сохранённым ключом некуда нажать, чтобы убрать его из списка")
	}
	if _, err := s.modelsActions(actionRequest{Action: "remove_provider_models", Target: p}); err != nil {
		t.Fatal(err)
	}
	if findDisconnect() || !s.eng.ProviderDisconnected(p) || s.eng.ProviderKey(p) != "test-key" {
		t.Fatal("провайдер должен скрыться с сохранённым ключом и больше не предлагать отключение")
	}
}
