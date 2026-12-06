package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/auth"
)

// Общий поиск сводит разделы меню, все чаты и настройки (ux-audit-fixes
// 6.7); гостю «Вход и доступ» не показывается, пустой запрос — пустой список.
func TestJumpFindsSectionsChatsAndSettings(t *testing.T) {
	s, st := testServer(t)
	if _, err := st.CreateChat("Поставщик бумаги"); err != nil {
		t.Fatal(err)
	}
	s.dropSettingsIndex()
	hits := s.jump("почта", false)
	if len(hits) == 0 || hits[0].Kind != "раздел" {
		t.Fatalf("по «почта» первым не раздел: %+v", hits)
	}
	if got := s.jump("поставщик", false); len(got) == 0 || got[0].Kind != "чат" || !strings.HasPrefix(got[0].Addr, "chat:") {
		t.Errorf("чат не нашёлся: %+v", got)
	}
	var setting bool
	idx := s.settingsIndex()
	if idx == nil || len(idx.Entries) == 0 {
		t.Fatal("индекс настроек пуст")
	}
	found := s.jump(strings.ToLower(idx.Entries[len(idx.Entries)/2].Title), false)
	for _, h := range found {
		setting = setting || h.Kind == "настройка" && strings.Contains(h.Addr, "^")
	}
	if !setting {
		t.Errorf("по названию настройки из индекса не нашлась настройка с подсветкой строки: %+v", found)
	}
	for _, h := range s.jump("токены доступа", true) {
		if strings.Contains(h.Addr, "settings:access") {
			t.Errorf("гостю нашёлся «Вход и доступ»: %+v", h)
		}
	}
	// вкладка находится по имени, даже пустая без сети
	var folders bool
	for _, h := range s.jump("папки", false) {
		folders = folders || strings.HasSuffix(h.Addr, "~folders")
	}
	if !folders {
		t.Errorf("по «папки» не нашлась вкладка «Папки» ящика: %+v", s.jump("папки", false))
	}
	if got := s.jump("  ", false); len(got) != 0 {
		t.Errorf("пустой запрос дал %d строк", len(got))
	}
	if len(s.jump("а", false)) > jumpLimit {
		t.Error("строк больше предела")
	}
	// ручка: под правом «ui», без кэша
	r := httptest.NewRequest(http.MethodGet, jumpPath+"?q=почта", nil)
	r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1:8765"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"раздел"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("ручка: %d %s %q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}
	if auth.ScopeFor(jumpPath) != "ui" {
		t.Errorf("ручке нужно право %q, ждали ui", auth.ScopeFor(jumpPath))
	}
}
