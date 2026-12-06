package auth

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestRegisteredTokenKeepsIdentityUntilRevoked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const value = SessionPrefix + "fixture"
	result, err := db.Exec(`INSERT INTO api_tokens (name, hash, scopes, created) VALUES (?, ?, ?, ?)`,
		"тест", store.HashSecret(value), "ui", "2026-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	req.RemoteAddr = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer "+value)
	a := New(st)
	if identity := a.Identify(req); identity.Kind != "token" || identity.Token.ID != id {
		t.Fatalf("зарегистрированный токен не опознан: %s", identity.Kind)
	}
	if err := st.RevokeToken(id); err != nil {
		t.Fatal(err)
	}
	if identity := a.Identify(req); identity.Kind != "none" {
		t.Fatalf("доступ после отзыва: %s", identity.Kind)
	}
}
