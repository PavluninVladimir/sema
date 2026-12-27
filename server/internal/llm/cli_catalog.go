package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"strings"
	"time"
)

// IDs are passed as argv values, never parsed as command lines or patterns.
var clientID = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./:+-]{0,239}$")

func withClientModel(client, id string) ([]string, error) {
	args := append([]string(nil), cliArgs[client]...)
	if clientID.MatchString(id) {
		switch client {
		case "codex":
			return append(args[:len(args)-1], "--model", id, "-"), nil
		case "pi":
			provider, model, ok := strings.Cut(id, "/")
			if ok && clientID.MatchString(model) && clientID.MatchString(provider) {
				return append(args, "--provider", provider, "--model", model), nil
			}
		}
	}
	return nil, fmt.Errorf("проверьте идентификатор модели %s", client)
}

type catalogBuffer struct{ buf bytes.Buffer }

func (b *catalogBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 8<<20 {
		return 0, fmt.Errorf("каталог слишком большой")
	}
	return b.buf.Write(p)
}

func ClientModels(ctx context.Context, client string) ([]string, error) {
	if LocalModelsOnly(ctx) {
		return nil, ErrLocalModelsOnly
	}
	var args []string
	switch client {
	case "codex":
		args = []string{"debug", "models"}
	case "pi":
		args = append(append([]string(nil), cliArgs["pi"]...), "--list-models")
	default:
		return nil, fmt.Errorf("клиент не поддерживает получение списка моделей")
	}
	path, err := ClientPath(client)
	if err != nil {
		return nil, fmt.Errorf("клиент %s не установлен", client)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c := cliProvider{command: client, args: args}
	cmd, cleanup, err := c.prepare(ctx, path, "")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var out, diagnostic catalogBuffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	cmd.WaitDelay = time.Second
	if LocalModelsOnly(ctx) {
		return nil, ErrLocalModelsOnly
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("не удалось получить модели %s. Проверьте версию программы и вход в аккаунт", client)
	}
	raw := out.buf.Bytes()
	// Pi may print its listing on stderr even on success. Never return the
	// raw output to the UI (a diagnostic may contain paths or credentials).
	if client == "pi" && !bytes.Contains(raw, []byte("provider")) {
		raw = diagnostic.buf.Bytes()
	}
	ids := clientModelIDs(client, raw)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s не вернул доступных моделей. Проверьте вход и обновите список", client)
	}
	return ids, nil
}
func clientModelIDs(client string, data []byte) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if _, err := withClientModel(client, id); err == nil && id != client && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	switch client {
	case "codex":
		var listing struct {
			Models []struct{ Slug, Visibility string }
		}
		if json.Unmarshal(data, &listing) == nil {
			for _, m := range listing.Models {
				if m.Visibility == "list" {
					add(m.Slug)
				}
			}
		}
	case "pi":
		header := false
		for _, l := range strings.Split(string(data), "\n") {
			fields := strings.Fields(l)
			if len(fields) < 2 {
				continue
			}
			if fields[0] == "provider" && fields[1] == "model" {
				header = true
				continue
			}
			if header && len(fields) >= 6 && (fields[4] == "yes" || fields[4] == "no") && !strings.Contains(fields[0], "/") {
				add(fields[0] + "/" + fields[1])
			}
		}
	}
	return ids
}

// Pi loads explicit -e files even with --no-extensions. Only inspect the
// user's global provider modules, never project files or paths from a model.
// Invocation loads just the module of the selected provider.
func piProviderArgs(args []string) []string {
	provider := ""
	listing := false
	for i, a := range args {
		if a == "--list-models" {
			listing = true
		}
		if a == "--provider" && i+1 < len(args) {
			provider = args[i+1]
		}
	}
	if !listing && provider == "" {
		return args
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return args
	}
	dir := filepath.Join(home, ".pi", "agent", "extensions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return args
	}
	out := append([]string(nil), args...)
	for _, entry := range entries {
		name := entry.Name()
		switch filepath.Ext(name) {
		case ".ts", ".js", ".mjs":
		default:
			continue
		}
		id := strings.TrimSuffix(name, filepath.Ext(name))
		if !clientID.MatchString(id) || !listing && id != provider || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, name)
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, (512<<10)+1))
		f.Close()
		if err != nil || len(raw) > 512<<10 || !bytes.Contains(raw, []byte(".registerProvider(")) {
			continue
		}
		// Avoid loading a generic extension just because it mentions the API.
		if !bytes.Contains(raw, []byte("\""+id+"\"")) && !bytes.Contains(raw, []byte("'"+id+"'")) {
			continue
		}
		out = append(out, "-e", path)
	}
	return out
}
