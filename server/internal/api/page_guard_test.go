package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// HSTS — только на публичном адресе входа по https, и только когда хост
// запроса — он (ux-audit-fixes 1.1).
func TestHSTSOnlyOnPublicHTTPSOrigin(t *testing.T) {
	s, st := testServer(t)
	h := s.Handler()
	cases := []struct {
		origin, host, days string
		want               bool
	}{
		{"https://sema.example.com", "sema.example.com", "", true},
		{"https://sema.example.com", "sema.example.com:443", "", true},
		{"https://sema.example.com", "SEMA.example.com", "", true},
		{"https://sema.example.com", "sema.local:8443", "", false},
		{"https://sema.example.com", "127.0.0.1:8765", "", false},
		{"https://sema.example.com", "evil.example.com", "", false},
		{"http://sema.example.com", "sema.example.com", "", false},
		{"https://sema.local:8443", "sema.local:8443", "", false},
		{"https://192.168.1.10:8443", "192.168.1.10:8443", "", false},
		{"https://sema.example.com", "sema.example.com", "0", false},
	}
	for _, c := range cases {
		if err := st.SetSetting(auth.SettingOrigin, c.origin); err != nil {
			t.Fatal(err)
		}
		days := c.days
		if days == "" {
			days = "1"
		}
		if err := st.SetSetting(store.WebHSTSDays.Key, days); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		got := w.Header().Get("Strict-Transport-Security")
		if (got != "") != c.want {
			t.Errorf("origin %s, host %s, days %s: HSTS %q, ждали есть=%v", c.origin, c.host, days, got, c.want)
		}
		if strings.Contains(got, "includeSubDomains") {
			t.Errorf("HSTS не должен касаться соседних имён: %q", got)
		}
		if c.want && got != "max-age=86400" {
			t.Errorf("срок по умолчанию — сутки, а не %q", got)
		}
	}
}

// Политика страницы стоит на всех ответах оболочки, а ручки со своей —
// письмо и ссылка на файл — её перекрывают (ux-audit-fixes 1.2).
func TestPagePolicyOnShellAndScreens(t *testing.T) {
	s, _ := testServer(t)
	h := s.Handler()
	for _, p := range []string{"/", "/login", "/app.js", "/ui?screen=health", "/api/health"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		csp := w.Header().Get("Content-Security-Policy")
		for _, need := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'",
			"base-uri 'self'", "connect-src 'self'", "report-uri " + cspReportPath} {
			if !strings.Contains(csp, need) {
				t.Errorf("%s: в политике нет %q: %s", p, need, csp)
			}
		}
		if d := directive(csp, "script-src"); strings.Contains(d, "'unsafe-inline'") || d == "" {
			t.Errorf("%s: скрипты должны пускаться своими и по отпечатку, а не словом unsafe-inline: %q", p, d)
		}
		if strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: unsafe-eval в политике: %s", p, csp)
		}
	}
}

// Хост попадает в политику только чистым: заголовок Host пишет клиент.
func TestPagePolicyHostIsSanitized(t *testing.T) {
	if p := pagePolicy("evil.com; script-src *"); strings.Contains(p, "evil") {
		t.Fatalf("грязный хост попал в политику: %s", p)
	}
	if p := pagePolicy("sema.example.com:8443"); !strings.Contains(p, "wss://sema.example.com:8443") {
		t.Fatalf("провод живого обновления не назван: %s", p)
	}
}

// Встроенные скрипты оболочки и страницы входа пропускаются по отпечатку,
// а в разметке нет ни одного обработчика в атрибуте (ux-audit-fixes 1.3).
func TestNoInlineHandlersInMarkup(t *testing.T) {
	attr := regexp.MustCompile(`\son[a-z]+\s*=\s*["']`)
	for _, f := range []string{"../web/markup.go", "../web/static/index.html"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := attr.FindString(string(b)); m != "" {
			t.Errorf("%s: обработчик в атрибуте (%q) — политика страницы его не выполнит, место ему в app.js", f, m)
		}
	}
	if m := attr.FindString(loginPage); m != "" {
		t.Errorf("страница входа: обработчик в атрибуте %q", m)
	}
	if len(loginScriptHashes()) == 0 {
		t.Error("у страницы входа не посчитан отпечаток скрипта")
	}
}

// Отчёт браузера о нарушении принимается без входа, считается и не
// хранит значений (ux-audit-fixes 1.4).
func TestCSPReportAccepted(t *testing.T) {
	s, _ := testServer(t)
	h := s.Handler()
	before, _ := cspLog.Day(time.Now())
	body := `{"csp-report":{"document-uri":"https://sema.example.com/#screen=chat:7","violated-directive":"script-src-elem","effective-directive":"script-src-elem","blocked-uri":"https://evil.example.com/x.js?token=секрет"}}`
	r := httptest.NewRequest(http.MethodPost, cspReportPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/csp-report")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("отчёт не принят: %d %s", w.Code, w.Body.String())
	}
	n, last := cspLog.Day(time.Now())
	if n != before+1 {
		t.Errorf("нарушений за сутки %d, ждали %d", n, before+1)
	}
	if strings.Contains(last, "секрет") || strings.Contains(last, "x.js") || !strings.Contains(last, "evil.example.com") {
		t.Errorf("в счёт попало лишнее или не то: %q", last)
	}
	big := httptest.NewRequest(http.MethodPost, cspReportPath, strings.NewReader(`{"csp-report":{"x":"`+strings.Repeat("a", 9<<10)+`"}}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, big)
	if w.Code == http.StatusNoContent {
		t.Error("отчёт больше 8 КБ принят")
	}
	junk := httptest.NewRequest(http.MethodPost, cspReportPath, strings.NewReader(`{"hello":1}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, junk)
	if w.Code != http.StatusBadRequest {
		t.Errorf("не отчёт принят как отчёт: %d", w.Code)
	}
}

func directive(csp, name string) string {
	for _, part := range strings.Split(csp, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, name+" ") {
			return part
		}
	}
	return ""
}
