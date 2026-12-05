package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestTypeSafeProviderConnectScreen(t *testing.T) {
	s, _ := testServer(t)
	connect := mustDoc(t, s, entityAddr(modelsScreen, modelsNew, ""))
	markup, err := json.Marshal(connect)
	if err != nil || !strings.Contains(string(markup), engine.TypeSafeProvider) {
		t.Fatalf("в списке подключения нет TypeSafe: %v", err)
	}

	const token = "test-key-not-for-render"
	addr, err := s.modelsActions(actionRequest{Action: "load_catalog", Params: map[string]string{
		"provider": engine.TypeSafeProvider, "key": token,
	}})
	if err != nil || addr != providerAddr(engine.TypeSafeProvider, providerTabKey) ||
		s.eng.ProviderKey(engine.TypeSafeProvider) != token {
		t.Fatalf("провайдер не подключился: %q, %v", addr, err)
	}
	if s.eng.JevPolicy().Mode != engine.JevOff {
		t.Fatal("сохранение ключа включило запросы")
	}
	doc := mustDoc(t, s, addr)
	markup, err = json.Marshal(doc)
	html := string(markup)
	if err != nil || !strings.Contains(html, "jev-mail-policy") || strings.Contains(html, token) {
		t.Fatalf("экран настроек отсутствует или раскрыл ключ: %v", err)
	}
}
