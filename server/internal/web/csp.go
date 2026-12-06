package web

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"regexp"
	"sync"
)

// Встроенные скрипты оболочки пропускаются политикой страницы (CSP) по
// отпечатку, а не словом 'unsafe-inline': отпечаток пускает ровно этот
// текст, и чужой скрипт, внедрённый в экран, не выполнится, даже если
// экранирование где-то подведёт. Отпечаток считается по тому, что уходит
// браузеру, — после подстановки метки сборки.

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// ScriptHash — источник CSP вида 'sha256-…' для текста скрипта.
func ScriptHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// InlineHashes — отпечатки всех встроенных скриптов документа.
func InlineHashes(doc string) []string {
	var out []string
	for _, m := range inlineScript.FindAllStringSubmatch(doc, -1) {
		out = append(out, ScriptHash(m[1]))
	}
	return out
}

var shellHashes = sync.OnceValue(func() []string {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		return nil
	}
	b, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return nil
	}
	return InlineHashes(string(prepare("index.html", b).raw))
})

// ShellScriptHashes — отпечатки встроенных скриптов index.html этой сборки.
func ShellScriptHashes() []string { return append([]string(nil), shellHashes()...) }
