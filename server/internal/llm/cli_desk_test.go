package llm

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDeskClientIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX fixture")
	}
	for _, name := range []string{"pi", "codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("SEMA_DESK_KEY", "test-only-key")
			t.Setenv("OPENAI_API_KEY", "test-only-provider")
			prog := `#!/bin/sh
test -z "$SEMA_DESK_KEY$OPENAI_API_KEY" || exit 99
case "$*" in *тестовый*) exit 95;; esac
case "$0" in
*/pi) case "$*" in *--no-tools*--no-mcp*) ;; *) exit 91;; esac;;
*/codex) case "$*" in *--ignore-user-config*read-only*shell_tool*) ;; *) exit 92;; esac;;
*/claude) case "$*" in *--tools*--strict-mcp-config*) ;; *) exit 93;; esac;;
esac
cat
`
			if err := os.WriteFile(filepath.Join(dir, name), []byte(prog), 0700); err != nil {
				t.Fatal(err)
			}
			c := newCLI(name, config.Provider{BaseURL: name})
			if err := c.Available(); err != nil {
				t.Fatal(err)
			}
			answer, err := c.Complete(context.Background(), "тестовый запрос\nвторая строка")
			if err != nil || !strings.Contains(answer, "тестовый запрос\nвторая строка") {
				t.Fatalf("%v %q", err, answer)
			}
		})
	}
	if _, err := ClientPath("sema-nonexistent-program-29341"); err == nil {
		t.Fatal("missing client")
	}
}
