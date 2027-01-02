package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const developmentScreen = "settings:development"

type developmentRole struct {
	Name, Prompt, Model, Fallback, Prefix, Executor string
	Skills                                          []string
	Code, Memory, Previous                          bool
	Budget, Output                                  int
}
type developmentCatalog struct {
	Roles  []developmentRole
	Skills map[string]string
	Teams  []struct {
		Name   string
		Stages [][]string
	}
}

func devFolder() (string, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(home, ".sema-agent", "development"), nil
}

func (s *Server) deskDevelopment(doc *Document) error {
	if !doc.deskLive {
		return errors.New("Каталог доступен владельцу в приложении на Mac")
	}
	raw, v, e := s.eng.Store().DevelopmentCatalog()
	if e != nil {
		return e
	}
	var c developmentCatalog
	if raw != "" {
		if e = json.Unmarshal([]byte(raw), &c); e != nil {
			return e
		}
	}
	doc.Heading = "Команда разработки"
	ver := strconv.FormatInt(v, 10)
	doc.Components = []Component{{Type: "section", Title: "Каталог станции", Children: []Component{
		{Type: "row", Subtitle: "Роли, навыки и команды", Caption: fmt.Sprintf("Версия %d · ролей %d · навыков %d · команд %d", v, len(c.Roles), len(c.Skills), len(c.Teams)), Actions: []Action{
			{Action: "development_import", Target: ver, Label: "Из агента", Confirm: "Заменить каталог в Сёме настройками локального агента?"},
			{Action: "development_export", Target: ver, Label: "Для агента", Confirm: "Передать каталог в локальную панель для загрузки?"}}},
		{Type: "row", Subtitle: "Временный доступ", Caption: "Отзыв действует для следующих обращений исполнителей станции.", Actions: []Action{{Action: "development_revoke", Label: "Отозвать все", Confirm: "Отозвать все временные разрешения команды?"}}},
	}}}
	for i, r := range c.Roles {
		doc.Components = append(doc.Components, Component{Type: "form", ID: fmt.Sprintf("dev-role-%d", i), Title: r.Name, Fields: []Field{
			{Type: "text", Name: "model", Label: "Модель", Value: r.Model},
			{Type: "text", Name: "skills", Label: "Навыки через запятую", Value: strings.Join(r.Skills, ", ")},
			{Type: "textarea", Name: "prompt", Label: "Системный промпт", Value: r.Prompt},
		}, Submit: &Action{Action: "development_role", Target: fmt.Sprintf("%s/%d", ver, i), Label: "Сохранить роль"}})
	}
	doc.Components = append(doc.Components, Component{Type: "form", ID: "development-new", Title: "Новая роль", Fields: []Field{
		{Type: "text", Name: "name", Label: "Название"}, {Type: "text", Name: "model", Label: "Модель"}, {Type: "textarea", Name: "prompt", Label: "Системный промпт"},
	}, Submit: &Action{Action: "development_role", Target: ver + "/new", Label: "Создать роль"}})
	return nil
}
func (s *Server) developmentAction(req actionRequest) (string, error) {
	if !req.desk || !strings.HasPrefix(req.Action, "development_") {
		return "", errUnhandled
	}
	dir, e := devFolder()
	if e != nil {
		return "", e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	publish := func(file string, b []byte) (string, error) {
		f, e := os.CreateTemp(dir, ".publish-")
		if e != nil {
			return "", e
		}
		defer os.Remove(f.Name())
		_, e = f.Write(b)
		ce := f.Close()
		if e != nil {
			return "", e
		}
		if ce != nil {
			return "", ce
		}
		return developmentScreen, os.Rename(f.Name(), filepath.Join(dir, file))
	}
	if req.Action == "development_revoke" {
		return publish("revocation", []byte(rand.Text()))
	}
	raw, v, e := s.eng.Store().DevelopmentCatalog()
	if e != nil {
		return "", e
	}
	ver, key, _ := strings.Cut(req.Target, "/")
	if ver != strconv.FormatInt(v, 10) {
		return "", errors.New("обновите каталог")
	}
	var c developmentCatalog
	if raw != "" {
		if e = json.Unmarshal([]byte(raw), &c); e != nil {
			return "", e
		}
	}
	switch req.Action {
	case "development_export":
		if raw == "" {
			return "", errors.New("каталог пуст")
		}
		return publish("desk-catalog.json", []byte(raw))
	case "development_import":
		r, e := os.OpenRoot(dir)
		if e != nil {
			return "", e
		}
		defer r.Close()
		b, e := r.ReadFile("settings.json")
		if e != nil {
			return "", errors.New("сначала сохраните проект в агенте")
		}
		c = developmentCatalog{}
		if len(b) > 2<<20 || json.Unmarshal(b, &c) != nil || len(c.Roles) == 0 {
			return "", errors.New("проверьте настройки агента")
		}
	case "development_role":
		if key == "new" {
			name := strings.TrimSpace(req.Params["name"])
			if name == "" {
				return "", errors.New("введите название роли")
			}
			for _, r := range c.Roles {
				if name == r.Name {
					return "", errors.New("такая роль уже есть")
				}
			}
			c.Roles = append(c.Roles, developmentRole{Name: name, Budget: 3000, Output: 1200, Skills: []string{}})
			key = strconv.Itoa(len(c.Roles) - 1)
		}
		i, e := strconv.Atoi(key)
		if e != nil || i < 0 || i >= len(c.Roles) {
			return "", errors.New("нет такой роли")
		}
		r := &c.Roles[i]
		r.Prompt = strings.TrimSpace(req.Params["prompt"])
		r.Model = strings.TrimSpace(req.Params["model"])
		if r.Prompt == "" || r.Model == "" {
			return "", errors.New("укажите модель и инструкцию")
		}
		r.Skills = []string{}
		for _, n := range strings.Split(req.Params["skills"], ",") {
			n = strings.TrimSpace(n)
			if n != "" {
				if c.Skills[n] == "" {
					return "", fmt.Errorf("нет навыка %q", n)
				}
				r.Skills = append(r.Skills, n)
			}
		}
	default:
		return "", errUnhandled
	}
	if c.Skills == nil {
		c.Skills = map[string]string{}
	}
	if c.Teams == nil {
		c.Teams = []struct {
			Name   string
			Stages [][]string
		}{}
	}
	data, e := json.Marshal(c)
	if e != nil {
		return "", e
	}
	return developmentScreen, s.eng.Store().SaveDevelopmentCatalog(string(data), v)
}
