package web

import (
	"crypto/sha256"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
)

// Одно и то же содержимое шрифта не должно лежать под двумя адресами:
// браузер качает каждый адрес отдельно (ux-audit-fixes 9.1). Так Golos
// весил 222 КБ вместо 55.
func TestFontFilesAreDistinctAndAllUsed(t *testing.T) {
	sub, _ := fs.Sub(files, "static")
	css, err := fs.ReadFile(sub, "fonts.css")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`url\(/(fonts/[^)]+)\)`).FindAllStringSubmatch(string(css), -1) {
		used[m[1]] = true
	}
	seen := map[[32]byte]string{}
	entries, _ := fs.ReadDir(sub, "fonts")
	for _, e := range entries {
		name := "fonts/" + e.Name()
		b, _ := fs.ReadFile(sub, name)
		sum := sha256.Sum256(b)
		if other, dup := seen[sum]; dup {
			t.Errorf("%s и %s — один и тот же файл: браузер скачает его дважды", other, name)
		}
		seen[sum] = name
		if !used[name] {
			t.Errorf("%s не упомянут в fonts.css — лишний вес в бинарнике", name)
		}
	}
	for name := range used {
		if _, err := fs.Stat(sub, name); err != nil {
			t.Errorf("fonts.css ссылается на %s, а файла нет", name)
		}
	}
}

// Шрифты хранятся неделю, а не спрашиваются каждый раз. Значки — нет
// нарочно: у них правила оболочки, чтобы новый значок был виден сразу
// после обновления (TestIconsServedOpenly).
func TestFontsCachedForAWeek(t *testing.T) {
	h := Handler()
	for _, p := range []string{"/fonts/golos-cyr.woff2", "/fonts/golos-lat.woff2"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if got := w.Header().Get("Cache-Control"); got != "public, max-age=604800" {
			t.Errorf("%s: Cache-Control %q", p, got)
		}
	}
}
