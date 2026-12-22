package llm

import (
	"context"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClientModelSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "must-not-inherit")
	for _, tt := range []struct{ client, listing, id, flags string }{
		{"codex", `echo '{"models":[{"slug":"gpt-test","visibility":"list"},{"slug":"private","visibility":"hide"},{"slug":"gpt-test","visibility":"list"},{"slug":"--arg","visibility":"list"}]}'`, "gpt-test", "--model gpt-test -"},
		{"pi", `printf 'provider  model  context max-out thinking images\nlocal  org/test:8b 128K 20K yes no\n' >&2`, "local/org/test:8b", "--provider local --model org/test:8b"},
	} {
		script := `#!/bin/sh
test -z "$OPENAI_API_KEY" || exit 11
case "$*" in
 "debug models"|*"--list-models") ` + tt.listing + `; exit 0;;
esac
printf '%s\n' "$*"
cat
`
		if err := os.WriteFile(filepath.Join(dir, tt.client), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		ids, err := ClientModels(context.Background(), tt.client)
		if err != nil || !reflect.DeepEqual(ids, []string{tt.id}) {
			t.Fatalf("%s: %v %v", tt.client, ids, err)
		}
		c := newCLI("model", config.Provider{BaseURL: tt.client, Model: tt.id})
		result, err := c.Complete(context.Background(), "test-prompt")
		if err != nil || !strings.HasSuffix(result, tt.flags+"\ntest-prompt") || strings.Count(result, "test-prompt") != 1 {
			t.Fatal(err, result)
		}
		if !strings.Contains(result, "--no-tools") && !strings.Contains(result, "--sandbox read-only") {
			t.Fatal(result)
		}
	}
	for _, raw := range []string{"--help", "pi/--help", "a b", "a/val\nue", "a/", "a/*"} {
		if _, err := withClientModel("pi", raw); err == nil {
			t.Fatal(raw)
		}
	}
}
