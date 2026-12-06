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
	if err != nil || strings.Contains(html, "jev-mail-policy") || strings.Contains(html, token) ||
		!strings.Contains(html, modelsScreen+"~classifier") {
		t.Fatalf("на карточке TypeSafe должны остаться ключ и переход к роли: %v", err)
	}
}

func TestClassifierRoleAvailableWithoutTypeSafe(t *testing.T) {
	s, _ := testServer(t)
	doc := mustDoc(t, s, mailClassifierScreen)
	raw, err := json.Marshal(doc)
	screen := string(raw)
	jev := findByID(doc.Components, "mail-classifier-jev-setup")
	if err != nil || !strings.Contains(screen, "mail-classifier-model") ||
		!strings.Contains(screen, "Подключить TypeSafe") || strings.Contains(screen, "refresh_jev_catalog") ||
		jev == nil || !jev.Collapsed {
		t.Fatalf("для работы классификатора не должен требоваться ключ: %v", err)
	}
}

func TestSaveJevShadowReportsOnlyMissingAttemptBudget(t *testing.T) {
	s, _ := testServer(t)
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "test-key"); err != nil {
		t.Fatal(err)
	}
	_, err := s.modelsActions(actionRequest{Action: "save_jev_policy", Params: map[string]string{
		"mode": "Тень", "model": "jev", "timeout": "500", "parallel": "2", "confidence": "80",
		"daily": "1000", "attempt": "0", "p95": "0", "input": "0", "output": "0", "false_spam": "0", "missed": "0",
	}})
	if err == nil || !strings.Contains(err.Error(), "лимит на попытку") || strings.Contains(err.Error(), "ключ") {
		t.Fatalf("ожидали указание только на поле бюджета, получили %v", err)
	}
	if s.eng.JevPolicy().Mode != engine.JevOff {
		t.Fatal("теневой режим включился без резерва")
	}
}

func TestJevUSDUsesExactMicroAmounts(t *testing.T) {
	for _, tc := range []struct {
		input  string
		micros int64
	}{
		{"0", 0}, {"0,000005", 5}, {".001", 1000}, {"1.25", 1_250_000},
		{"9223372036854.775807", 9223372036854775807},
	} {
		micros, err := parseJevUSD(tc.input)
		if err != nil || micros != tc.micros {
			t.Errorf("%q → %d, %v; ожидалось %d микро-USD", tc.input, micros, err, tc.micros)
			continue
		}
		if roundTrip, err := parseJevUSD(formatJevUSD(micros)); err != nil || roundTrip != micros {
			t.Errorf("отображение %d микро-USD искажает сумму: %s", micros, formatJevUSD(micros))
		}
	}
	for _, input := range []string{"", ".", "0.0000001", "1e-6", "-1", "9223372036854.775808"} {
		if _, err := parseJevUSD(input); err == nil {
			t.Errorf("некорректная сумма %q принята", input)
		}
	}
}
