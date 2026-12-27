package web

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	_ "image/png"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Значки приложения — часть оболочки и открыты без входа: iPhone просит их
// без cookie, когда человек кладёт Сёму на экран «Домой», и 401 вместо
// картинки означает безликую букву на сером. В файлах ничего, кроме
// картинки, нет — вход тут ничего не защищает.
func TestEveryIconIsShell(t *testing.T) {
	ents, err := files.ReadDir("static")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "icon") {
			continue
		}
		seen++
		if !IsShell("/" + e.Name()) {
			t.Errorf("/%s лежит среди файлов оболочки, но без входа не отдаётся", e.Name())
		}
	}
	if seen < 6 {
		t.Fatalf("значков найдено %d — поиск сломан и тест ничего не проверяет", seen)
	}
	for _, p := range []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/favicon.ico"} {
		if !IsShell(p) {
			t.Errorf("%s не открыт без входа: система просит его сама", p)
		}
	}
	// открыто ровно перечисленное: соседние имена — нет
	for _, p := range []string{"/icon-secret.png", "/apple-touch-icon-x.png", "/favicon.icox", "/fonts/", "/static/icon.svg", "/ui", "/do"} {
		if IsShell(p) {
			t.Errorf("%s открыт без входа, а перечислен не был", p)
		}
	}
}

// Всё, на что ссылаются манифест и страница, открыто без входа: имя,
// разошедшееся со списком, снова дало бы 401 молча.
func TestIconsNamedByManifestAndPageAreShell(t *testing.T) {
	data, err := files.ReadFile("static/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Icons []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	refs := []string{}
	for _, ic := range manifest.Icons {
		refs = append(refs, ic.Src)
	}
	page := httptest.NewRecorder()
	Handler().ServeHTTP(page, httptest.NewRequest("GET", "/", nil))
	for _, m := range regexp.MustCompile(`<link rel="(?:icon|apple-touch-icon|mask-icon)" href="([^"?]+)(?:\?[^"]*)?"`).FindAllStringSubmatch(page.Body.String(), -1) {
		refs = append(refs, m[1])
	}
	if len(refs) < 5 {
		t.Fatalf("ссылок на значки найдено %d — разбор сломан", len(refs))
	}
	h := Handler()
	for _, ref := range refs {
		if !IsShell(ref) {
			t.Errorf("%s назван в манифесте или странице, а без входа не отдаётся", ref)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", ref, nil))
		if w.Code != 200 || strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s: код %d, тип %q — отдалась не картинка", ref, w.Code, w.Header().Get("Content-Type"))
		}
	}
}

// Значок отдаётся с настоящим типом, по правилам кэша оболочки (отпечаток
// сборки, 304 на повтор) и не пережатым: PNG уже сжат сам.
func TestIconsServedLikeShell(t *testing.T) {
	h := Handler()
	cases := []struct {
		path, typ string
		width     int
	}{
		{"/icon-180.png", "image/png", 180},
		{"/icon-192.png", "image/png", 192},
		{"/icon-512.png", "image/png", 512},
		{"/icon-maskable-512.png", "image/png", 512},
		{"/icon.svg", "image/svg+xml", 0},
		{"/icon-maskable.svg", "image/svg+xml", 0},
		{"/apple-touch-icon.png", "image/png", 180},
		{"/apple-touch-icon-precomposed.png", "image/png", 180},
		{"/favicon.ico", "image/vnd.microsoft.icon", 0},
		{"/favicon.svg", "image/svg+xml", 0},
		{"/safari-pinned-tab.svg", "image/svg+xml", 0},
		{"/favicon-16x16.png", "image/png", 16},
		{"/favicon-32x32.png", "image/png", 32},
		{"/favicon-48x48.png", "image/png", 48},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s: код %d", c.path, w.Code)
			continue
		}
		if got := w.Header().Get("Content-Type"); got != c.typ {
			t.Errorf("%s: тип %q, ждали %q", c.path, got, c.typ)
		}
		etag := w.Header().Get("ETag")
		if !strings.Contains(etag, Build()) {
			t.Errorf("%s: отпечаток не привязан к сборке: %q", c.path, etag)
		}
		// значки хранятся неделю, как шрифты (ux-audit-fixes 9.5): ETag
		// сборки остаётся, и после недели браузер переспрашивает по нему
		if w.Header().Get("Cache-Control") != "public, max-age=604800" {
			t.Errorf("%s: значок не кэшируется неделю: %q", c.path, w.Header().Get("Cache-Control"))
		}
		if c.width > 0 {
			if w.Header().Get("Content-Encoding") != "" {
				t.Errorf("%s: PNG пережат — он сжат сам", c.path)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
			if err != nil || cfg.Width != c.width {
				t.Errorf("%s: отдалась не та картинка (%v, ширина %d, ждали %d)", c.path, err, cfg.Width, c.width)
			}
		}
		r2 := httptest.NewRequest("GET", c.path, nil)
		r2.Header.Set("If-None-Match", etag)
		w2 := httptest.NewRecorder()
		h.ServeHTTP(w2, r2)
		if w2.Code != 304 {
			t.Errorf("%s: на тот же отпечаток ждали 304, пришло %d", c.path, w2.Code)
		}
	}
}

func TestFaviconAndSplash(t *testing.T) {
	h := Handler()
	get := func(path string) []byte {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: HTTP %d", path, w.Code)
		}
		return w.Body.Bytes()
	}
	page := get("/")
	if !bytes.Contains(page, splashIcon) || !bytes.Contains(page, []byte(IconLinks())) || bytes.Contains(page, []byte("<!--SEMA_")) {
		t.Fatal("заставка или значки вкладки не подставлены")
	}
	sw := get("/sw.js")
	for _, file := range []string{"favicon.ico", "favicon.svg", "favicon-16x16.png", "favicon-32x32.png", "favicon-48x48.png", "safari-pinned-tab.svg"} {
		path := "/" + file + "?v=" + Build()
		if !bytes.Contains(page, []byte(path)) || !bytes.Contains(sw, []byte(path)) {
			t.Errorf("%s нет в странице или кэше", path)
		}
	}
	ico := get("/favicon.ico")
	if len(ico) < 54 || !bytes.Equal(ico[:6], []byte{0, 0, 1, 0, 3, 0}) {
		t.Fatal("нужен ICO с тремя размерами")
	}
	for i, size := range []byte{16, 32, 48} {
		desc := ico[6+i*16:][:16]
		n := int(binary.LittleEndian.Uint32(desc[8:12]))
		start := int(binary.LittleEndian.Uint32(desc[12:16]))
		if desc[0] != size || desc[1] != size || start < 54 || n <= 0 || start > len(ico)-n {
			t.Fatalf("повреждён размер %d в ICO", size)
		}
	}
}
