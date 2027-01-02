package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
)

// Сёма на Mac говорит со своим Сёмой по пропуску приложения: экраны и действия
// открыты по петле, с соседней машины тот же пропуск не значит ничего, а
// местный вход без пропуска остаётся закрытым.
func TestDeskTokenOpensScreensAndActionsByLoopbackOnly(t *testing.T) {
	s, st := testServer(t)
	if err := st.SetSetting(auth.SettingLocalOpen, "false"); err != nil {
		t.Fatal(err)
	}
	token := "sema_d_" + strings.Repeat("k9", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		t.Setenv(auth.DeskTokenEnv, "")
		_, _ = auth.TakeDeskToken()
	})
	if w := doRequest(s, "GET", "/api/ui?screen=inbox", "", "127.0.0.1:5000", token); w.Code != http.StatusOK {
		t.Fatalf("экран по пропуску приложения: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(s, "POST", "/api/action", `{"action":"noop","screen":"inbox"}`, "127.0.0.1:5000", token); w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
		t.Fatalf("действие по пропуску приложения отклонено: %d", w.Code)
	}
	if w := doRequest(s, "GET", "/api/ui?screen=inbox", "", "192.168.1.20:5000", token); w.Code != http.StatusUnauthorized {
		t.Fatalf("пропуск приложения пустил соседнюю машину: %d", w.Code)
	}
	if w := doRequest(s, "GET", "/api/ui?screen=inbox", "", "127.0.0.1:5000", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("петля без пропуска пущена при выключенном местном входе: %d", w.Code)
	}
}
