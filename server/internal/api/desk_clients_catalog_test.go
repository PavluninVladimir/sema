package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestDeskClientModelsCatalog(t *testing.T) {
	s, _ := testServer(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := func(command, output string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n"+output+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	script("codex", `echo '{"models":[{"slug":"gpt-test","visibility":"list"}]}'`)
	script("pi", `printf 'provider model context max-out thinking images\nlocal text-1 48K 4K no no\nlocal text-2 48K 4K yes no\n' >&2`)
	if err := s.eng.AddModel(engine.ModelConf{Name: "Pi", Type: "cli", BaseURL: "pi", Model: "pi"}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.AddModel(engine.ModelConf{Name: "gpt-test", Type: "openai", BaseURL: "http://127.0.0.1:8000/v1", Model: "gpt-test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetActiveProvider("Pi"); err != nil {
		t.Fatal(err)
	}
	connect := func(target string) error {
		_, err := s.modelsActions(actionRequest{Action: "add_cli_model", Target: target})
		return err
	}
	check := func() {
		t.Helper()
		if s.eng.ActiveProvider() != "Pi" {
			t.Fatal("existing default changed")
		}
		doc := &Document{desk: true}
		if err := s.buildModels(doc, modelsScreen, "", "", 50); err != nil {
			t.Fatal(err)
		}
		for _, opts := range [][]string{doc.OptionSets["модели"], modelsWithProviderList(s)} {
			count := map[string]int{}
			for _, opt := range opts {
				name := modelName(opt)
				count[name]++
				if name == "Pi" || name == "Codex" || strings.Contains(opt, " · Pi · ") {
					t.Fatalf("alias %q in %v", opt, opts)
				}
			}
			for _, id := range []string{"gpt-test", "gpt-test [codex]", "local/text-1", "local/text-2"} {
				if count[id] != 1 {
					t.Fatalf("%s in %v", id, opts)
				}
			}
		}
	}
	for range 2 {
		for _, target := range []string{"Pi", "Codex (подписка)"} {
			if err := connect(target); err != nil {
				t.Fatal(err)
			}
		}
		check()
	}
	script("pi", `printf 'provider model context max-out thinking images\nlocal text-1 48K 4K no no\n' >&2`)
	if err := connect("Pi"); err != nil {
		t.Fatal(err)
	}
	for _, v := range modelsWithProviderList(s) {
		if modelName(v) == "local/text-2" {
			t.Fatal("stale model")
		}
	}
	script("pi", `printf 'provider model context max-out thinking images\nlocal text-1 48K 4K no no\nlocal text-2 48K 4K yes no\n' >&2`)
	if err := connect("Pi"); err != nil {
		t.Fatal(err)
	}
	script("pi", "echo private-diagnostic >&2; exit 1")
	if err := connect("Pi"); err == nil || strings.Contains(err.Error(), "private-diagnostic") {
		t.Fatal(err)
	}
	check()
}
