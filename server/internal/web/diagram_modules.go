package web

import (
	"io/fs"
	"net/http"
	"strings"
)

const diagramRoot = "diagram-modules"

// Редакторы запускаются с непрозрачным origin, даже если страницу открыть
// отдельно. Данные страницы передаёт родитель по MessageChannel.
const diagramPolicy = "sandbox allow-scripts; default-src 'none'; frame-ancestors 'self'; " +
	"script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; " +
	"img-src data: blob:; worker-src blob:; connect-src 'none'; " +
	"frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"

func diagramAsset(name string) bool {
	module, asset, ok := strings.Cut(name, "/")
	if !ok || !fs.ValidPath(name) || (module != "bpmn" && module != "swagger" && module != "excalidraw") {
		return false
	}
	switch asset {
	case "index.html", "editor.js", "editor.css":
		return true
	}
	return module == "excalidraw" && strings.HasPrefix(asset, "fonts/") && strings.HasSuffix(asset, ".woff2")
}

// Оболочка публична, как app.js. В список включаем только встроенные
// ресурсы редакторов. Ни доступа к страницам Вики, ни маршрутов API здесь нет.
func appendDiagramAssets(paths []string) []string {
	const root = "static/" + diagramRoot
	_ = fs.WalkDir(files, root, func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && diagramAsset(strings.TrimPrefix(name, root+"/")) {
			paths = append(paths, strings.TrimPrefix(name, "static"))
		}
		return nil
	})
	return paths
}

// Проверка предшествует подстановке оболочки и ответу 304. Неизвестный
// адрес модуля не должен открывать главный экран внутри iframe.
func serveDiagramAsset(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if !IsShell(p) || p != r.URL.EscapedPath() {
		http.NotFound(w, r)
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
		return false
	}
	h := w.Header()
	switch {
	case strings.HasSuffix(p, "/index.html"):
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", diagramPolicy)
	case strings.HasSuffix(p, ".woff2"):
		// Без allow-same-origin браузер запрашивает шрифты с Origin: null.
		// Только публичные woff2 получают CORS без credentials.
		h.Set("Access-Control-Allow-Origin", "*")
	}
	return true
}
