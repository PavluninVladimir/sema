package api

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

// Охрана страницы: политика CSP и HSTS (ux-audit-fixes, группа 1).
//
// Сёма показывает много чужого текста — письма, мессенджеры, страницы,
// ответы моделей. Экранирует его `html/template`, и это первый рубеж.
// CSP — второй: если экранирование где-то подведёт, внедрённый скрипт не
// выполнится (скрипты только свои: файлы оболочки и встроенные по
// отпечатку), а выполнившийся не отправит данные на чужой адрес
// (`connect-src`). Ручки с собственной политикой (тело письма, ссылка на
// файл, хранилища) ставят её сами и перекрывают эту.

// cspReportPath — куда браузер шлёт отчёты о нарушениях политики. Ручка
// открыта без входа: отчёт отправляет сам браузер, иногда без cookie.
const cspReportPath = "/api/csp-report"

// pagePolicy — CSP страниц оболочки. Хозяин запроса нужен только для
// провода живого обновления: `'self'` в connect-src покрывает ws(s) не во
// всех браузерах, поэтому адрес провода назван явно.
func pagePolicy(host string) string {
	scripts := append([]string{"'self'"}, web.ShellScriptHashes()...)
	scripts = append(scripts, loginScriptHashes()...)
	connect := "'self'"
	if h := safeHost(host); h != "" {
		connect += " wss://" + h + " ws://" + h
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src " + strings.Join(scripts, " "),
		// стили в атрибутах — часть разметки экранов (цвет точки, ширина
		// полосы); скрипта в стиле не бывает, поэтому здесь можно
		"style-src 'self' 'unsafe-inline'",
		// картинки модулей и превью страниц бывают по чужим https-адресам;
		// исполнить картинка ничего не может
		"img-src 'self' data: blob: https:",
		"font-src 'self'",
		"connect-src " + connect,
		"media-src 'self' blob: data:",
		// рамка письма — свой адрес (mailbody.go)
		"frame-src 'self'",
		"worker-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
		"report-uri " + cspReportPath,
	}, "; ")
}

// safeHost — имя и порт из заголовка Host, если в них нет ничего, кроме
// допустимых знаков: заголовок пишет клиент, и в политику он попадает
// только чистым.
func safeHost(host string) string {
	if host == "" || len(host) > 255 {
		return ""
	}
	for _, c := range host {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '-' || c == ':' || c == '[' || c == ']'
		if !ok {
			return ""
		}
	}
	return host
}

var loginScriptHashes = sync.OnceValue(func() []string { return web.InlineHashes(loginPage) })

// guardPage — заголовки охраны для любого ответа: политика страницы и, на
// публичном адресе, HSTS.
func (s *Server) guardPage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", pagePolicy(r.Host))
	if days := s.hstsDays(r.Host); days > 0 {
		h.Set("Strict-Transport-Security", "max-age="+strconv.Itoa(days*86400))
	}
}

// hstsDays — срок HSTS для этого имени, 0 — заголовка не нужно. Только
// публичный адрес входа по https: на `.local`, по IP и на localhost свой
// сертификат, и запомненный браузером HSTS не дал бы пройти через
// предупреждение о нём. Без `includeSubDomains`: соседние имена домена
// — не дело Сёмы. По http браузер заголовок игнорирует сам, но и не
// отдаём: заголовок говорит о том, что есть.
func (s *Server) hstsDays(reqHost string) int {
	days := s.eng.Store().SettingInt(store.WebHSTSDays)
	if days <= 0 || s.auth == nil {
		return 0
	}
	o, err := url.Parse(s.auth.Origin())
	if err != nil || o.Scheme != "https" {
		return 0
	}
	if !publicName(o.Hostname()) || !strings.EqualFold(hostOnly(reqHost), o.Hostname()) {
		return 0
	}
	return days
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return strings.Trim(h, "[]")
}

// publicName — имя из публичного DNS, а не своей сети.
func publicName(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || h == "localhost" || net.ParseIP(h) != nil {
		return false
	}
	for _, suf := range []string{".local", ".localhost", ".lan", ".home", ".internal", ".home.arpa", ".test"} {
		if strings.HasSuffix(h, suf) {
			return false
		}
	}
	return strings.Contains(h, ".")
}

// ---- отчёты о нарушениях ----

// cspReports — счёт нарушений за сутки в памяти: что за директива и откуда
// хотели взять. Значений из отчёта не храним: в адресе блокированного
// бывают токены, в документе — адрес экрана.
type cspReports struct {
	mu     sync.Mutex
	times  []time.Time
	last   string
	minute time.Time
	inMin  int
}

var cspLog = &cspReports{}

const cspPerMinute = 60

func (c *cspReports) add(now time.Time, what string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.minute) >= time.Minute {
		c.minute, c.inMin = now, 0
	}
	if c.inMin >= cspPerMinute {
		return false
	}
	c.inMin++
	c.trim(now)
	c.times = append(c.times, now)
	c.last = what
	return true
}

func (c *cspReports) trim(now time.Time) {
	i := 0
	for i < len(c.times) && now.Sub(c.times[i]) > 24*time.Hour {
		i++
	}
	c.times = c.times[i:]
}

// Day — нарушений за сутки и последнее.
func (c *cspReports) Day(now time.Time) (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trim(now)
	return len(c.times), c.last
}

// handleCSPReport — отчёт браузера о нарушении политики страницы. Принимает
// и старую форму (`{"csp-report": {…}}`, report-uri), и Reporting API
// (массив `{type, body}`).
func (s *Server) handleCSPReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "только POST", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil {
		http.Error(w, "отчёт больше 8 КБ", http.StatusRequestEntityTooLarge)
		return
	}
	what := cspWhat(body)
	if what == "" {
		http.Error(w, "это не отчёт CSP", http.StatusBadRequest)
		return
	}
	if cspLog.add(time.Now(), what) {
		log.Printf("CSP: нарушение %s", what)
	}
	w.WriteHeader(http.StatusNoContent)
}

// cspWhat — «директива ← источник», источник без пути и запроса.
func cspWhat(body []byte) string {
	type rep struct {
		Directive  string `json:"effective-directive"`
		Violated   string `json:"violated-directive"`
		Blocked    string `json:"blocked-uri"`
		Directive2 string `json:"effectiveDirective"`
		Blocked2   string `json:"blockedURL"`
	}
	var one struct {
		R *rep `json:"csp-report"`
	}
	var many []struct {
		Type string `json:"type"`
		Body *rep   `json:"body"`
	}
	var r *rep
	if json.Unmarshal(body, &one) == nil && one.R != nil {
		r = one.R
	} else if json.Unmarshal(body, &many) == nil && len(many) > 0 && many[0].Body != nil {
		r = many[0].Body
	}
	if r == nil {
		return ""
	}
	d := firstNonEmpty(r.Directive, r.Directive2, strings.Fields(r.Violated + " ")[0])
	b := firstNonEmpty(r.Blocked, r.Blocked2)
	if u, err := url.Parse(b); err == nil && u.Host != "" {
		b = u.Scheme + "://" + u.Host
	} else if i := strings.IndexAny(b, ":/?#"); i > 0 {
		b = b[:i]
	}
	if d == "" {
		return ""
	}
	if b == "" {
		b = "встроенное"
	}
	return clipRunes(d+" ← "+b, 120)
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return strings.TrimSpace(x)
		}
	}
	return ""
}
