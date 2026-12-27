package llm

// Провайдер типа cli — модель по подписке через официальный клиент вендора
// (Claude Code, Codex). Клиент запускается подпроцессом, промпт уходит ему
// на вход, ответ читается со стандартного вывода. Ключей нет, поэтому и
// шифровать нечего; расплата — лимиты подписки и зависимость от чужой
// программы, установленной на машине.
//
// К веб-сессиям личного кабинета Сёма не обращается: это нарушает условия
// вендоров и ломается при первом их обновлении.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
)

type cliProvider struct {
	custom   bool
	modelErr error
	name     string
	command  string   // claude | codex | своя программа
	args     []string // аргументы неинтерактивного режима
}

// cliArgs — как позвать известные клиенты без интерактивного режима.
// Это значения по умолчанию: в справочнике провайдеров их можно поменять,
// если вендор изменит вызов.
var cliArgs = map[string][]string{
	"claude": {"-p", "--tools", "", "--no-session-persistence", "--disable-slash-commands", "--strict-mcp-config", "--setting-sources", "", "--no-chrome"},
	"codex":  {"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--sandbox", "read-only", "--disable", "shell_tool", "--disable", "apps", "--disable", "multi_agent_v2", "--color", "never", "-"},
	"pi":     {"-p", "--no-session", "--no-tools", "--no-extensions", "--no-mcp", "--no-skills", "--no-context-files", "--no-prompt-templates"},
}

// ClientPath проверяет наличие программы без запуска, запроса в сеть и входа.
func ClientPath(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	if _, known := cliArgs[name]; known {
		dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
		if home, err := os.UserHomeDir(); err == nil {
			dirs = append([]string{filepath.Join(home, ".local", "bin")}, dirs...)
		}
		for _, dir := range dirs {
			if !filepath.IsAbs(dir) {
				continue
			}
			if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return path, nil
			}
		}
	}
	return "", exec.ErrNotFound
}

func (c *cliProvider) prepare(ctx context.Context, path, prompt string) (*exec.Cmd, func(), error) {
	if _, ok := cliArgs[c.command]; !ok || c.custom {
		// Действующие пользовательские адаптеры имеют собственный протокол.
		return exec.CommandContext(ctx, path, append(append([]string{}, c.args...), prompt)...), func() {}, nil
	}
	dir, err := os.MkdirTemp("", "sema-client-*")
	if err != nil {
		return nil, nil, err
	}
	args := c.args
	if c.command == "pi" {
		args = piProviderArgs(args)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = []string{"PATH=" + filepath.Dir(path) + string(os.PathListSeparator) + os.Getenv("PATH"), "NO_COLOR=1"}
	// Вход выполнен самим пользователем в приложении клиента. Не наследуем
	// переменные окружения с ключами и настройками доступа к серверу Сёмы.
	for _, k := range []string{"HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "SystemRoot", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		if value, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+value)
		}
	}
	return cmd, func() { _ = os.RemoveAll(dir) }, nil
}
func newCLI(name string, p config.Provider) *cliProvider {
	cmd := strings.TrimSpace(p.BaseURL)
	if cmd == "" {
		cmd = strings.TrimSpace(p.Model)
	}
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return &cliProvider{name: name}
	}
	c := &cliProvider{name: name, command: fields[0]}
	if len(fields) > 1 {
		c.custom = true
		c.args = fields[1:]
	} else {
		c.args = cliArgs[c.command]
		if (c.command == "pi" || c.command == "codex") && p.Model != "" && p.Model != c.command {
			c.args, c.modelErr = withClientModel(c.command, p.Model)
		}
	}
	return c
}

func (c *cliProvider) Name() string { return c.name }

func (c *cliProvider) Complete(ctx context.Context, prompt string) (string, error) {
	if LocalModelsOnly(ctx) {
		return "", ErrLocalModelsOnly
	}
	if c.modelErr != nil {
		return "", c.modelErr
	}
	path, err := ClientPath(c.command)
	if err != nil {
		return "", fmt.Errorf("клиент %q не установлен на этой машине", c.command)
	}
	// клиенту нужно время: он ходит в облако вендора сам
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cmd, cleanup, err := c.prepare(ctx, path, prompt)
	if err != nil {
		return "", err
	}
	defer cleanup()
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	started := time.Now()
	if LocalModelsOnly(ctx) {
		return "", ErrLocalModelsOnly
	}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		var ferr error
		if strings.Contains(strings.ToLower(msg), "login") || strings.Contains(msg, "auth") {
			ferr = fmt.Errorf("клиент %s требует входа по подписке", c.command)
		} else {
			if _, known := cliArgs[c.command]; known && !c.custom {
				ferr = fmt.Errorf("клиент %s не ответил. Проверьте версию программы и вход в аккаунт", c.command)
			} else {
				ferr = fmt.Errorf("клиент %s: %s", c.command, clipLine(msg))
			}
		}
		report(ctx, c.name, "text", prompt, "", Usage{}, started, ferr)
		return "", ferr
	}
	answer := strings.TrimSpace(out.String())
	if answer == "" {
		err := fmt.Errorf("клиент %s ответил пусто за %.0f с", c.command, time.Since(started).Seconds())
		report(ctx, c.name, "text", prompt, "", Usage{}, started, err)
		return "", err
	}
	report(ctx, c.name, "text", prompt, answer, Usage{}, started, nil) // usage клиент не отдаёт — оценка
	return answer, nil
}

// Available — установлен ли клиент; настройки показывают это человеку.
func (c *cliProvider) Available() error {
	_, err := ClientPath(c.command)
	if err != nil {
		return fmt.Errorf("не установлен")
	}
	return nil
}

func clipLine(s string) string {
	s = strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	if r := []rune(s); len(r) > 160 {
		return string(r[:160])
	}
	return s
}
