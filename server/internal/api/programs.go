package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const programScreen = modelsScreen + "~programs"
const connectClientScreen = modelsScreen + "@new"

type programState struct {
	mu                         sync.Mutex
	running, notice, code, who string
	ids                        map[string][]string
}

func (s *Server) programOverview(doc *Document) Component {
	place := "на сервере Сёмы"
	if auth.DeskOn() {
		place = "на этом Mac"
	}
	return Component{Type: "section", Title: "Клиенты ИИ", Children: []Component{{Type: "row", Subtitle: "Pi и Codex", Caption: "Установка, вход и выполнение задач " + place + ".", Actions: []Action{{Action: "$goto", Target: programScreen, Label: "Настроить"}}}}}
}
func (s *Server) programView(doc *Document) error {
	if !doc.modelControlLive || doc.delegated {
		return store.ErrFederation
	}
	doc.Heading = "Pi и Codex"
	doc.Subheading = "Установка, вход и выполнение задач происходят на сервере Сёмы. Настройки сохраняются на сервере."
	if auth.DeskOn() {
		doc.Subheading = "Установка, вход и выполнение задач происходят на этом Mac."
	}
	for _, client := range []string{"pi", "codex"} {
		s.clientSetup(doc, client)
	}
	if !auth.DeskOn() {
		doc.Components = append(doc.Components, Component{Type: "form", ID: "pi-import", Title: "Настройки Pi с Mac", Fields: []Field{{Type: "text", Name: "catalog", Label: "Провайдеры и модели", Hint: "В SemaDesk нажмите «Скопировать настройки Pi» и вставьте список сюда. Вход выполните отдельно. Адрес 127.0.0.1 указывает на сервер, а не на Mac."}}, Submit: &Action{Action: "program_import", Target: "pi", Label: "Добавить провайдеров", Confirm: "Добавить новые адреса и модели в Pi на сервере? Проверьте, что доверяете адресам.", ConfirmOK: "Добавить"}})
	}
	s.showDeviceCode(doc, doc.programWho)
	return nil
}
func providerOptions(ids []string, provider string) ([]string, []string) {
	var providers, models []string
	for _, id := range ids {
		name, item, ok := strings.Cut(id, "/")
		if !ok || name == "" || item == "" {
			continue
		}
		if !slices.Contains(providers, name) {
			providers = append(providers, name)
		}
		if name == provider {
			models = append(models, item)
		}
	}
	sort.Strings(providers)
	sort.Strings(models)
	return providers, models
}
func (s *Server) clientSetup(doc *Document, client string) {
	st := &s.programs
	st.mu.Lock()
	ids := slices.Clone(st.ids[client])
	running, notice := st.running, st.notice
	st.mu.Unlock()
	name := deskClients[client]
	_, err := llm.ClientPath(client)
	row := Component{Type: "row", Subtitle: name, Badge: "Установлен"}
	action := func(key, label, confirm string) Action {
		return Action{Action: "program_" + key, Target: client, Label: label, Confirm: confirm, ConfirmOK: label}
	}
	if err != nil {
		row.Badge = "Не установлен"
		row.Actions = []Action{action("install", "Установить "+name, "Установить "+name+" из npm для пользователя, под которым работает Сёма?")}
	} else {
		row.Actions = []Action{action("models", "Получить модели", ""), action("login", "Войти в "+name, "Начать вход через браузер с помощью кода устройства?")}
		if client == "pi" {
			row.Caption = "Выберите провайдера и модель из каталога Pi. Вход через браузер доступен для подписки ChatGPT."
		}
	}
	if running != "" {
		row.Actions = nil
	}
	section := Component{Type: "section", Title: "Подключение · " + name, Children: []Component{row}}
	if notice != "" && strings.HasPrefix(notice, name+" · ") {
		section.Children = append(section.Children, Component{Type: "row", Subtitle: notice, Actions: []Action{{Action: "$goto", Target: programScreen, Label: "Обновить статус"}}})
	}
	if err == nil && len(ids) > 0 {
		if client == "pi" {
			providers, _ := providerOptions(ids, "")
			for _, provider := range providers {
				_, models := providerOptions(ids, provider)
				section.Children = append(section.Children, programForm(client, provider, models))
			}
		} else {
			section.Children = append(section.Children, programForm(client, "", ids))
		}
	}
	doc.Components = append(doc.Components, section)
	if client == "pi" && running == "" && err == nil {
		doc.Components = append(doc.Components, piProviderForm())
	}
}
func programForm(client, provider string, models []string) Component {
	title := deskClients[client]
	target := client
	if provider != "" {
		title += " · " + provider
		target += "/" + provider
	}
	return Component{Type: "form", ID: "program-" + strings.ReplaceAll(target, "/", "-"), Style: formRows, Title: title,
		Fields: []Field{{Type: "picker", Name: "model", Label: "Модель", Options: models, Value: models[0]}, {Type: "text", Name: "name", Label: "Как назвать", Hint: "Если оставить пустым, Сёма возьмёт имя модели"}},
		Submit: &Action{Action: "program_connect", Target: target, Label: "Подключить модель", Style: "primary"}}
}
func (s *Server) programAction(req actionRequest) error {
	if !req.owner || req.ctx == nil || strings.HasPrefix(req.who, "profile:") || s.eng.SelectedProfilePeer() != "" || s.eng.Store().ProfileMode() != store.ProfileNormal || (req.Screen != programScreen && req.Screen != connectClientScreen) {
		return store.ErrFederation
	}
	client, provider, _ := strings.Cut(req.Target, "/")
	if client != "pi" && client != "codex" {
		return store.ErrFederation
	}
	st := &s.programs
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running != "" {
		return errors.New("дождитесь завершения предыдущей операции")
	}
	if req.Action == "program_provider" && req.Target == "pi" {
		home, err := programHome()
		if err != nil {
			return err
		}
		raw, err := newPiProvider(req.Params)
		if err != nil {
			return err
		}
		if err = importPiCatalog(home, raw); err != nil {
			return err
		}
		delete(st.ids, "pi")
		st.notice = "Pi · провайдер добавлен. Получите модели заново"
		return nil
	}
	if req.Action == "program_import" && req.Target == "pi" && !auth.DeskOn() {
		home, err := programHome()
		if err != nil {
			return err
		}
		if err := importPiCatalog(home, []byte(req.Params["catalog"])); err != nil {
			return err
		}
		delete(st.ids, "pi")
		st.notice = "Pi · список сохранён на сервере. Получите модели заново"
		return nil
	}
	if req.Action == "program_connect" {
		id := req.Params["model"]
		if client == "pi" {
			if provider == "" || strings.Contains(provider, "/") {
				return store.ErrFederation
			}
			id = provider + "/" + id
		} else if provider != "" {
			return store.ErrFederation
		}
		if !slices.Contains(st.ids[client], id) {
			return errors.New("обновите каталог и выберите модель из списка")
		}
		name := strings.TrimSpace(req.Params["name"])
		if name == "" {
			name = id
		}
		if err := s.eng.AddModel(engine.ModelConf{Name: name, Type: "cli", BaseURL: client, Model: id}); err != nil {
			return err
		}
		st.notice = deskClients[client] + " · подключена модель " + name
		return nil
	}
	if req.Target != client {
		return store.ErrFederation
	}
	label := map[string]string{"program_install": "идёт установка", "program_models": "получаю модели", "program_login": "ожидаю входа"}[req.Action]
	if label == "" {
		return store.ErrFederation
	}
	if req.Action == "program_install" {
		if _, err := llm.ClientPath(client); err == nil {
			return errors.New("программа уже установлена")
		}
	}
	st.running = client
	st.notice = deskClients[client] + " · " + label
	st.code = ""
	st.who = req.who
	go s.runProgram(client, req.Action)
	return nil
}
func (s *Server) runProgram(client, action string) {
	st := &s.programs
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	var ids []string
	var err error
	var msg string
	switch action {
	case "program_models":
		ids, err = llm.ClientModels(ctx, client)
		msg = fmt.Sprintf("доступно моделей — %d", len(ids))
	case "program_install":
		msg = "программа установлена. Войдите и получите список моделей"
		err = installProgram(ctx, client)
	case "program_login":
		msg = "вход подтверждён. Получите список моделей"
		err = loginProgram(ctx, client, func(code string) { st.mu.Lock(); defer st.mu.Unlock(); st.code = code })
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err != nil {
		msg = err.Error()
	}
	if st.ids == nil {
		st.ids = map[string][]string{}
	}
	st.ids[client] = ids
	st.notice = deskClients[client] + " · " + msg
	st.running = ""
	st.code = ""
	st.who = ""
}
func (s *Server) showDeviceCode(doc *Document, who string) {
	st := &s.programs
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.code == "" || who == "" || who != st.who {
		return
	}
	doc.Components = append([]Component{{Type: "section", Title: "Вход в " + deskClients[st.running], Children: []Component{{Type: "row", Subtitle: "Код устройства · " + st.code, Caption: "Введите код на странице OpenAI. Не передавайте код другим людям. После входа обновите статус.", Actions: []Action{{Action: "$open", Target: "https://auth.openai.com/codex/device", Label: "Открыть страницу входа", Style: "primary"}}}}}}, doc.Components...)
}
func programHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || home == "/" {
		return "", errors.New("нет домашней папки Сёмы")
	}
	return home, nil
}
