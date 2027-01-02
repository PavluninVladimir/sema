package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type piModel struct {
	ID        string `json:"id"`
	Context   int    `json:"contextWindow"`
	Max       int    `json:"maxTokens"`
	Reasoning bool   `json:"reasoning"`
}
type piProvider struct {
	API    string    `json:"api"`
	URL    string    `json:"baseUrl"`
	Models []piModel `json:"models"`
}
type piSettings struct {
	Providers map[string]piProvider `json:"providers"`
}

var piName = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}$")
var piModelID = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.:/+-]{0,159}$")
var invalidCatalog = errors.New("вставьте список из SemaDesk без ключей, заголовков и команд")

func parsePiCatalog(data []byte) (piSettings, error) {
	var cfg piSettings
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) > 32768 || dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || len(cfg.Providers) == 0 || len(cfg.Providers) > 32 {
		return piSettings{}, invalidCatalog
	}
	for name, p := range cfg.Providers {
		if !piName.MatchString(name) || name == "__proto__" || name == "constructor" || len(p.Models) == 0 || len(p.Models) > 128 {
			return piSettings{}, invalidCatalog
		}
		switch p.API {
		case "openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai":
		default:
			return piSettings{}, invalidCatalog
		}
		u, e := url.Parse(p.URL)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.RawPath != "" || strings.ContainsAny(p.URL, "?#") || (u.Scheme != "https" && u.Scheme != "http") {
			return piSettings{}, invalidCatalog
		}
		switch u.Path {
		case "", "/", "/v1", "/v1/", "/api", "/api/v1":
		default:
			return piSettings{}, invalidCatalog
		}
		for _, m := range p.Models {
			if !piModelID.MatchString(m.ID) || m.Max <= 0 || m.Context <= 0 || m.Max > m.Context || m.Context > 10000000 {
				return piSettings{}, invalidCatalog
			}
		}
	}
	return cfg, nil
}

// Переносится только список провайдеров. Существующие учётные записи и
// провайдеры не заменяются. models.json может содержать секретные поля.
func importPiCatalog(home string, raw []byte) error {
	cfg, err := parsePiCatalog(raw)
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".pi", "agent")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return errors.New("не удалось создать папку Pi")
	}
	path := filepath.Join(dir, "models.json")
	prev, err := os.ReadFile(path)
	doc := map[string]json.RawMessage{}
	known := map[string]json.RawMessage{}
	if err == nil {
		if len(prev) > 1<<20 || json.Unmarshal(prev, &doc) != nil || doc == nil {
			return errors.New("существующие настройки Pi не удалось прочитать")
		}
		if p, exists := doc["providers"]; exists && (json.Unmarshal(p, &known) != nil || known == nil) {
			return errors.New("проверьте настройки провайдеров Pi")
		}
	} else if !os.IsNotExist(err) {
		return errors.New("не удалось открыть настройки Pi")
	}
	// У Pi сохранённый вход имеет приоритет над models.json. Не связываем
	// новый адрес с существующей учётной записью или встроенным провайдером.
	var accounts map[string]json.RawMessage
	authData, readErr := os.ReadFile(filepath.Join(dir, "auth.json"))
	if (readErr != nil && !os.IsNotExist(readErr)) || (readErr == nil && json.Unmarshal(authData, &accounts) != nil) {
		return errors.New("не удалось проверить список учётных записей Pi")
	}
	for name, p := range cfg.Providers {
		if _, ok := known[name]; ok {
			return errors.New("провайдер " + name + " уже настроен. Изменения не внесены")
		}
		if !strings.HasPrefix(name, "custom-") {
			name = "custom-" + name
		}
		if _, ok := known[name]; ok || accounts[name] != nil || !piName.MatchString(name) {
			return errors.New("провайдер " + name + " уже настроен. Изменения не внесены")
		}
		// Pi скрывает в списке модели без ключа даже у локального Ollama.
		known[name], err = json.Marshal(struct {
			piProvider
			Placeholder string `json:"apiKey"`
		}{p, "local"})
		if err != nil {
			return invalidCatalog
		}
	}
	doc["providers"], err = json.Marshal(known)
	if err != nil {
		return invalidCatalog
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return invalidCatalog
	}
	tmp, err := os.CreateTemp(dir, ".pi-models-*")
	if err != nil {
		return errors.New("нет доступа к папке Pi")
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	e := tmp.Close()
	current, checkErr := os.ReadFile(path)
	if err != nil || e != nil || (!os.IsNotExist(checkErr) && checkErr != nil) || !bytes.Equal(prev, current) || os.Rename(tmp.Name(), path) != nil {
		return errors.New("не удалось сохранить список. Проверьте, не изменились ли настройки Pi")
	}
	return nil
}

func piProviderForm() Component {
	return Component{Type: "form", ID: "pi-endpoint", Title: "Подключить свой сервер моделей к Pi", Style: formRows, Fields: []Field{
		{Type: "text", Name: "provider", Label: "Провайдер", Hint: "Например, omlx или ollama. Отдельное имя защитит настройки подписки."},
		{Type: "picker", Name: "api", Label: "Формат API", Value: "openai-completions", Options: []string{"openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai"}},
		{Type: "text", Name: "address", Label: "Адрес API", Hint: "Укажите адрес, доступный машине с Сёмой. Не вставляйте ключи в адрес."},
		{Type: "text", Name: "models", Label: "Модели", Hint: "Идентификаторы моделей через запятую, как в каталоге провайдера."},
	}, Submit: &Action{Action: "program_provider", Target: "pi", Label: "Добавить провайдера", Confirm: "Сохранить новый адрес в настройках Pi? Запросы к выбранным моделям будут отправляться по этому адресу.", ConfirmOK: "Сохранить"}}
}

func newPiProvider(fields map[string]string) ([]byte, error) {
	name := strings.TrimSpace(fields["provider"])
	if !piName.MatchString(name) {
		return nil, errors.New("укажите короткое имя провайдера латиницей")
	}
	p := piProvider{API: fields["api"], URL: strings.TrimSpace(fields["address"])}
	seen := map[string]bool{}
	for _, id := range strings.Split(fields["models"], ",") {
		id = strings.TrimSpace(id)
		if !piModelID.MatchString(id) || seen[id] {
			return nil, errors.New("проверьте названия моделей и повторы")
		}
		seen[id] = true
		p.Models = append(p.Models, piModel{ID: id, Context: 8192, Max: 2048})
	}
	raw, err := json.Marshal(piSettings{Providers: map[string]piProvider{"custom-" + name: p}})
	if err != nil {
		return nil, invalidCatalog
	}
	if _, err = parsePiCatalog(raw); err != nil {
		return nil, errors.New("проверьте адрес API и названия моделей")
	}
	return raw, nil
}
