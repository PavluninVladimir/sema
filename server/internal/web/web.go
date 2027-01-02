// Пакет web — интерфейс Сёмы в браузере. Сервер отдаёт его из своего
// бинарника: рядом с исполняемым файлом ничего лежать не должно, иначе
// установка перестаёт быть одним файлом.
//
// Клиент тонкий, как и на маке: он рисует присланный документ UI-DSL и не
// знает ни про почту, ни про чеки. Новая способность появляется на
// сервере — в браузере она видна без пересборки клиента.
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"golang.org/x/net/http/httpguts"
)

//go:embed static
var files embed.FS

//go:embed static/favicon-links.html
var iconLinks string

//go:embed static/icon.svg
var splashIcon []byte

// IconLinks возвращает общие ссылки вкладки и экрана входа с версией сборки.
func IconLinks() string { return strings.ReplaceAll(iconLinks, buildMark, build) }

//go:embed dictionary.txt
var dictionary string

// Dictionary — типы словаря UI-DSL, которые умеет рисовать веб-клиент:
// договор, который сверяет тест сервера, а не устная договорённость.
func Dictionary() string { return dictionary }

// build — версия сборки оболочки: отпечаток всех вшитых файлов. Ни
// номера, ни даты не нужно: изменился хоть байт — изменился отпечаток,
// а одинаковая сборка на двух машинах даёт одинаковую версию.
var build = func() string {
	names := []string{}
	_ = fs.WalkDir(files, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, _ := files.ReadFile(n)
		h.Write([]byte(n))
		h.Write(b)
	}
	h.Write([]byte(iconSpriteName))
	h.Write(iconSprite)
	h.Write([]byte(shellStyleName))
	h.Write(shellStyles())
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// Build — версия сборки оболочки. Она же — имя кэша у служебного
// работника и заголовок X-Sema-Build у ответов: по ним клиент понимает,
// что держит устаревшую оболочку, и перезагружается.
func Build() string { return build }

// BuildHeader — заголовок с версией сборки в ответах на /ui и /do.
const BuildHeader = "X-Sema-Build"

// метка в файлах оболочки, на место которой подставляется версия сборки
const buildMark = "__СБОРКА__"

const shellStyleName = "shell.css"

// Сохраняет порядок каскада первого экрана, объединяя сетевые запросы.
var shellStyles = sync.OnceValue(func() []byte {
	var out bytes.Buffer
	for _, name := range []string{"fonts.css", "style.css", "desk_shell.css", "calendar_parity.css", "agenda_parity.css", "content_parity.css"} {
		data, err := files.ReadFile("static/" + name)
		if err != nil {
			panic(err)
		}
		out.Write(data)
		out.WriteByte('\n')
	}
	return compactShellCSS(stripCSS(out.Bytes()))
})

// compactShellCSS сохраняет пробельные токены между правилами и значениями.
// Лексер оставляет содержимое строк и URL как есть.
func compactShellCSS(src []byte) []byte {
	input := parse.NewInputBytes(src)
	defer input.Restore()
	lexer := css.NewLexer(input)
	var out bytes.Buffer
	out.Grow(len(src))
	offset := 0
	for {
		kind, token := lexer.Next()
		if kind == css.ErrorToken {
			out.Write(src[offset:])
			return out.Bytes()
		}
		offset += len(token)
		if kind == css.WhitespaceToken {
			out.WriteByte(' ')
			continue
		}
		out.Write(token)
	}
}

// stamped — файлы, в которых есть метка версии: они отдаются с подстановкой
var stamped = map[string]string{"workspace.html": "text/html; charset=utf-8", "sw.js": "text/javascript; charset=utf-8", "app.js": "text/javascript; charset=utf-8",
	"index.html": "text/html; charset=utf-8"}

// isIcon выбирает только графические файлы из встроенной оболочки.
func isIcon(name string) bool {
	switch name {
	case "favicon.ico", "favicon.svg", "safari-pinned-tab.svg",
		"favicon-16x16.png", "favicon-32x32.png", "favicon-48x48.png":
		return true
	}
	return strings.HasPrefix(name, "icon") && (strings.HasSuffix(name, ".png") || strings.HasSuffix(name, ".svg"))
}

// Два самых больших ресурса первого экрана сжимаем заранее. Запуск
// обработчика не ждёт сжатия, а первый запрос разделяет с ним одну работу.
var warmShell = sync.OnceFunc(func() {
	go func() {
		prepare(shellStyleName, shellStyles())
		if app, err := files.ReadFile("static/app.js"); err == nil {
			prepare("app.js", app)
		}
	}()
})

// Handler — отдача оболочки. Всё, кроме известных файлов, отвечает
// index.html: адреса экранов живут в самом клиенте (`/#screen=inbox`), и
// перезагрузка страницы не должна давать «404».
func Handler() http.Handler {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // собранный бинарник без интерфейса — это поломка сборки
	}
	fileServer := http.FileServer(http.FS(sub))
	warmShell()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == diagramRoot || strings.HasPrefix(name, diagramRoot+"/") {
			if !serveDiagramAsset(w, r) {
				return
			}
		}
		if name == "" {
			name = "index.html"
		}
		// имена, под которыми значок ищут сами системы, — те же файлы
		if real, ok := iconAliases[r.URL.Path]; ok {
			name = real
		}
		if _, err := fs.Stat(sub, name); err != nil && name != iconSpriteName && name != shellStyleName {
			// не файл, а экран клиента — отдаём оболочку
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			name = "index.html"
		}
		// ничего из оболочки не кэшируется браузером без проверки: у
		// вшитых файлов нет времени изменения, и браузеру нечем понять,
		// что после обновления сервера клиент стал другим. Понять ему
		// нечем — а спросить есть чем: отпечаток сборки и есть тот
		// признак, которого не хватало. Раньше «no-cache» без него
		// означал «качай целиком каждый заход»: стили, htmx и клиент —
		// это 170 КБ на любое открытие вкладки
		w.Header().Set("Cache-Control", "no-cache")
		// шрифты — исключение: они не меняются, а перекачивать их по
		// триста килобайт на каждый заход с телефона незачем
		// значки — так же (ux-audit-fixes 9.5): `icon-180.png` и соседи
		// меняются раз в годы, а телефон спрашивал их на каждом заходе
		if strings.HasPrefix(name, "fonts/") || isIcon(name) {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		// адрес с версией этой сборки (index.html просит файлы так): новая
		// сборка — новый адрес, поэтому такой ответ хранится год без проверок
		// (perf-pass 6.2). Чужая версия — как обычно, с проверкой
		// только сами файлы оболочки: страница и работник обязаны
		// проверяться каждый раз, а неизвестный путь отдаёт страницу
		if v := r.URL.Query().Get("v"); v != "" && v == build && name != "index.html" && name != "sw.js" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if compressible(name) {
			w.Header().Add("Vary", "Accept-Encoding")
		}
		etag := `"` + build + "-" + name + `"`
		w.Header().Set("ETag", etag)
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		var b []byte
		switch name {
		case iconSpriteName:
			b = iconSprite
		case shellStyleName:
			b = shellStyles()
		default:
			var readErr error
			b, readErr = sub.(fs.ReadFileFS).ReadFile(name)
			if readErr != nil {
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		if ct, ok := stamped[name]; ok {
			w.Header().Set("Content-Type", ct)
		} else if ct := contentType(name); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		p := prepare(name, b)
		// шрифты и картинки уже сжаты — их gzip только греет процессор;
		// про «сжато в самом формате» знаем только мы. Остальное сжато
		// заранее, один раз на сборку
		if len(p.br) > 0 && httpguts.HeaderValuesContainsToken(r.Header.Values("Accept-Encoding"), "br") {
			w.Header().Set("Content-Encoding", "br")
			_, _ = w.Write(p.br)
			return
		}
		if len(p.gz) > 0 && AcceptsGzip(r) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(p.gz)
			return
		}
		_, _ = w.Write(p.raw)
	})
}

// etagMatches — тот ли это отпечаток. Браузер шлёт список, а сильный
// отпечаток может приехать помеченным слабым (W/…) через прокси.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || part == etag || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

// contentType — что это за файл. http.FileServer определял это сам; отдавая
// файлы своими руками, мы обязаны сказать это сами, иначе браузер
// откажется исполнять стили и скрипты
func contentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".js"):
		return "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".json"), strings.HasSuffix(name, ".webmanifest"):
		return "application/manifest+json"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".ico"):
		return "image/vnd.microsoft.icon"
	case strings.HasSuffix(name, ".png"):
		return "image/png"
	case strings.HasSuffix(name, ".woff2"):
		return "font/woff2"
	}
	return ""
}

// compressible — есть ли смысл жать. Шрифты woff2 и картинки уже сжаты.
func compressible(name string) bool {
	switch contentType(name) {
	case "font/woff2", "", "image/png", "image/vnd.microsoft.icon":
		return false
	case "image/svg+xml":
		return true
	}
	return !strings.HasSuffix(name, ".jpg")
}

// Для установки с iPhone оба системных адреса ведут на один непрозрачный PNG.
var iconAliases = map[string]string{
	"/apple-touch-icon.png":             "icon-180.png",
	"/apple-touch-icon-precomposed.png": "icon-180.png",
}

// shellPaths — адреса оболочки, которые отдаются без входа: в них нет
// данных, а страница входа всё равно нужна раньше сессии. Считаются один
// раз: список просматривается на каждом запросе к Сёме.
var shellPaths = func() []string {
	out := []string{"/", "/index.html", "/workspace.html", "/workspace.js", "/app.js", "/htmx.js", "/style.css", "/fonts.css", "/" + shellStyleName, "/sw.js", "/manifest.webmanifest",
		"/desk_shell.js", "/desk_shell.css", "/calendar_parity.js", "/calendar_parity.css",
		"/agenda_parity.js", "/agenda_parity.css", "/wiki-editor.js", "/task_quick.js", "/personal_signals.js", "/content_parity.js", "/content_parity.css", "/project_workspace.css", "/" + iconSpriteName}
	// значки приложения — тоже оболочка, и все разом: iPhone просит
	// значок без cookie (до входа, из шторки «На экран “Домой”»), а в
	// файле ничего, кроме картинки, нет. Из встроенных файлов isIcon
	// выбирает графику. Шаблон ссылок остаётся внутренним.
	if ents, err := fs.ReadDir(files, "static"); err == nil {
		for _, e := range ents {
			if !e.IsDir() && isIcon(e.Name()) {
				out = append(out, "/"+e.Name())
			}
		}
	}
	for alias := range iconAliases {
		out = append(out, alias)
	}
	// сами файлы шрифтов — тоже часть оболочки: без них страница входа
	// осталась бы системным шрифтом, а вход бывает раньше сессии
	_ = fs.WalkDir(files, "static/fonts", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, "/"+strings.TrimPrefix(p, "static/"))
		}
		return nil
	})
	out = appendDiagramAssets(out)
	sort.Strings(out)
	return out
}()

// Paths — адреса оболочки, которые отдаются без входа.
func Paths() []string { return append([]string(nil), shellPaths...) }

var shellSet = func() map[string]bool {
	set := make(map[string]bool, len(shellPaths))
	for _, p := range shellPaths {
		set[p] = true
	}
	return set
}()

// IsShell — это адрес оболочки: ровно один из перечисленных в Paths.
func IsShell(path string) bool { return shellSet[path] }

// shellFile — файл оболочки, готовый к отдаче: метка сборки подставлена,
// комментарии вырезаны (strip.go), gzip и Brotli рассчитаны один раз. Раньше
// каждый запрос сжимался заново быстрым уровнем: 147 КБ по сети на холодный
// заход вместо 58 (perf-pass 6.1).
type shellFile struct{ raw, gz, br []byte }

var shellFiles sync.Map // имя → func() *shellFile, вычисляется один раз

func prepare(name string, b []byte) *shellFile {
	if v, ok := shellFiles.Load(name); ok {
		return v.(func() *shellFile)()
	}
	get, _ := shellFiles.LoadOrStore(name, sync.OnceValue(func() *shellFile {
		return encodeShellFile(name, b)
	}))
	return get.(func() *shellFile)()
}

func encodeShellFile(name string, b []byte) *shellFile {
	if _, ok := stamped[name]; ok {
		b = bytes.ReplaceAll(b, []byte(buildMark), []byte(build))
	}
	switch {
	case name == "index.html":
		// Заставка появляется до первого сетевого запроса за графикой.
		b = bytes.Replace(b, []byte("<!--SEMA_ICONS-->"), []byte(IconLinks()), 1)
		b = bytes.Replace(b, []byte("<!--SEMA_SPLASH-->"), splashIcon, 1)
	case strings.HasPrefix(name, diagramRoot+"/"):
		// Сборщик редактора уже подготовил JS и CSS, сохраняем исходные байты.
	case name == "htmx.js" || name == "wiki-editor.js":
		// уже сжат сборкой htmx: разбирать нечего
	case strings.HasSuffix(name, ".js"):
		b = stripJS(b)
	case strings.HasSuffix(name, ".css") && name != shellStyleName:
		b = stripCSS(b)
	}
	f := &shellFile{raw: b}
	if compressible(name) && len(b) >= gzipMin {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		_, _ = zw.Write(b)
		_ = zw.Close()
		f.gz = buf.Bytes()
		// Плотное сжатие окупается на двух заранее подготовленных файлах.
		// Остальные ресурсы готовятся по запросу, без долгого ожидания.
		if name == shellStyleName || name == "style.css" || strings.HasSuffix(name, ".js") {
			var out bytes.Buffer
			level := 6
			if name == shellStyleName {
				level = 11
			} else if name == "app.js" {
				level = 10
			}
			writer := brotli.NewWriterLevel(&out, level)
			_, _ = writer.Write(b)
			if writer.Close() == nil && out.Len() < len(f.gz) {
				f.br = out.Bytes()
			}
		}
	}
	return f
}
