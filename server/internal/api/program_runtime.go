package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/llm"
)

// Команда и пакет определены программой. Из формы не принимаются пути,
// параметры npm, имена пакетов или произвольные адреса входа.
func runtimeCommand(ctx context.Context, home, bin string, args ...string) (*exec.Cmd, error) {
	program, err := llm.ClientPath(bin)
	if err != nil && (bin == "node" || bin == "npm") {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"} {
			if program, err = exec.LookPath(filepath.Join(dir, bin)); err == nil {
				break
			}
		}
	}
	if err != nil {
		return nil, errors.New("не найдена программа " + bin + ". Для установки нужны Node.js 22.19 или новее и npm")
	}
	c := exec.CommandContext(ctx, program, args...)
	c.Dir = home
	c.Env = []string{"HOME=" + home, "PATH=" + filepath.Dir(program) + ":" + filepath.Join(home, ".local/bin") + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin", "NO_COLOR=1", "TERM=dumb", "LANG=en_US.UTF-8"}
	c.WaitDelay = 2 * time.Second
	return c, nil
}

func installProgram(ctx context.Context, client string) error {
	pkg := map[string]string{"pi": "@earendil-works/pi-coding-agent@1.12.0", "codex": "@openai/codex@0.180.0"}[client]
	if pkg == "" {
		return errors.New("неизвестный клиент")
	}
	home, err := programHome()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(home, 0700); err != nil {
		return errors.New("домашняя папка недоступна для записи")
	}
	prefix := filepath.Join(home, ".local")
	if _, err := os.Lstat(filepath.Join(prefix, "bin", client)); !os.IsNotExist(err) {
		return errors.New("путь установки уже занят")
	}
	cmd, err := runtimeCommand(ctx, home, "npm", "install", "--global", "--prefix", prefix, "--ignore-scripts", "--no-audit", "--no-fund", "--engine-strict", "--registry=https://registry.npmjs.org/", pkg)
	if err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, "NPM_CONFIG_USERCONFIG=/dev/null")
	if cmd.Run() != nil {
		return errors.New("установка не завершена. Проверьте Node.js, доступ к npm и права на домашнюю папку")
	}
	check, err := runtimeCommand(ctx, home, client, "--version")
	if err != nil || check.Run() != nil {
		return errors.New("после установки программа не прошла проверку версии")
	}
	return nil
}

// Используется OAuth самой Pi. Сёма получает только короткий код для ввода
// в браузере. Токены обрабатывает и сохраняет библиотека Pi на том же узле.
const piLoginJS = `
import {pathToFileURL} from 'node:url';
import {existsSync} from 'node:fs';
import path from 'node:path';
const root=process.argv[1];
const {AuthStorage}=await import(pathToFileURL(path.join(root,'dist/core/auth-storage.js')));
const ai=[path.join(root,'node_modules/@earendil-works/pi-ai/dist'),path.join(root,'../pi-ai/dist')].find(p=>existsSync(path.join(p,'auth/oauth/openai-codex.js')));
const {openaiCodexOAuth}=await import(pathToFileURL(path.join(ai,'auth/oauth/openai-codex.js')));
const creds=await openaiCodexOAuth.login({
 signal:AbortSignal.timeout(600000),
 prompt:async q=>{if(q.type==='select'&&q.options.some(o=>o.id==='device_code'))return 'device_code';throw Error('method');},
 notify:e=>{if(e.type==='device_code'&&e.verificationUri==='https://auth.openai.com/codex/device')console.log(e.userCode)}
});
await AuthStorage.create().modify('openai-codex',async()=>({...creds,type:'oauth'}));
`

var devicePattern = regexp.MustCompile(`\b[A-Z0-9]{4,5}-[A-Z0-9]{4,5}\b`)
var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func deviceCode(line string) string {
	return devicePattern.FindString(ansiPattern.ReplaceAllString(line, ""))
}
func piModule(home string) (string, error) {
	exe, err := llm.ClientPath("pi")
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", errors.New("не найден пакет Pi")
	}
	const module = "lib/node_modules/@earendil-works/pi-coding-agent"
	base := filepath.Dir(filepath.Dir(real))
	for _, root := range []string{filepath.Join(base, "libexec", module), filepath.Dir(base), filepath.Join(home, ".local", module), "/usr/local/" + module, "/opt/homebrew/" + module} {
		if _, err := os.Stat(filepath.Join(root, "dist/core/auth-storage.js")); err == nil && filepath.Base(root) == "pi-coding-agent" {
			return root, nil
		}
	}
	return "", errors.New("для входа установите совместимую версию Pi")
}
func loginProgram(ctx context.Context, client string, publish func(string)) error {
	home, err := programHome()
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch client {
	case "codex":
		cmd, err = runtimeCommand(ctx, home, "codex", "login", "--device-auth")
	case "pi":
		root, e := piModule(home)
		if e != nil {
			return e
		}
		cmd, err = runtimeCommand(ctx, home, "node", "--input-type=module", "-e", piLoginJS, root)
	default:
		return errors.New("неизвестный клиент")
	}
	if err != nil {
		return err
	}
	rd, wr := io.Pipe()
	cmd.Stdout = wr
	cmd.Stderr = wr
	done := make(chan bool, 1)
	go func() {
		found := false
		scanner := bufio.NewScanner(rd)
		for scanner.Scan() {
			if code := deviceCode(scanner.Text()); !found && code != "" {
				publish(code)
				found = true
			}
		}
		rd.Close()
		done <- found
	}()
	err = cmd.Run()
	wr.Close()
	ok := <-done
	if err != nil || !ok {
		return errors.New("вход не подтверждён. Проверьте доступность входа по коду устройства и повторите попытку")
	}
	return nil
}
