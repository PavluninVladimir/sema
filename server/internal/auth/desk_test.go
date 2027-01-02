package auth

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func deskRequest(remote, token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/ui?screen=inbox", nil)
	r.RemoteAddr = remote
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

// Пропуск приложения на Mac пускает только по петле, только верным значением и
// исчезает из окружения сразу при чтении: команды и модули Сёмы его не
// наследуют.
func TestDeskTokenOnlyByLoopback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "desk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t.Cleanup(func() { deskToken.Store(nil) })
	token := "sema_d_" + strings.Repeat("x7", 20)
	t.Setenv(DeskTokenEnv, token)
	got, err := TakeDeskToken()
	if err != nil || got != token {
		t.Fatalf("пропуск не принят: %q %v", got, err)
	}
	if _, still := os.LookupEnv(DeskTokenEnv); still {
		t.Fatal("пропуск остался в окружении — его унаследуют команды Сёмы")
	}
	a := New(st)
	if id := a.Identify(deskRequest("127.0.0.1:50000", token)); id.Kind != "desk" {
		t.Fatalf("приложение по петле не пущено: %s", id.Kind)
	}
	if id := a.Identify(deskRequest("[::1]:50000", token)); id.Kind != "desk" {
		t.Fatalf("приложение по петле IPv6 не пущено: %s", id.Kind)
	}
	for name, r := range map[string]*http.Request{
		"чужое значение":  deskRequest("127.0.0.1:50000", token+"z"),
		"без пропуска":    deskRequest("127.0.0.1:50000", ""),
		"соседняя машина": deskRequest("192.168.1.10:50000", token),
	} {
		if id := a.Identify(r); id.Kind == "desk" {
			t.Errorf("%s: пущен как приложение", name)
		}
	}
	proxied := deskRequest("127.0.0.1:50000", token)
	proxied.Header.Set("X-Forwarded-For", "203.0.113.7")
	if id := a.Identify(proxied); id.Kind == "desk" {
		t.Error("запрос через прокси пущен как приложение")
	}
}

func TestDeskTokenShortOrAbsent(t *testing.T) {
	t.Cleanup(func() { deskToken.Store(nil) })
	t.Setenv(DeskTokenEnv, "short")
	if _, err := TakeDeskToken(); err == nil {
		t.Fatal("короткий пропуск принят")
	}
	if DeskOn() {
		t.Fatal("после отказа пропуск действует")
	}
	t.Setenv(DeskTokenEnv, "")
	if v, err := TakeDeskToken(); v != "" || err != nil || DeskOn() {
		t.Fatalf("без переменной пропуск появился: %q %v", v, err)
	}
	if deskMatch("") {
		t.Fatal("пустое значение совпало с отсутствующим пропуском")
	}
}
