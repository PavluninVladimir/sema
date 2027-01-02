package api

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const projectSecretUpdateAction = "knowledge_project_secret_update"

var projectVaultRecordID = regexp.MustCompile("^_[a-zA-Z0-9_-]{1,127}$")

func splitProjectSecretRecord(arg string) (mode, id string, ok bool) {
	mode, id, ok = strings.Cut(arg, ":")
	return mode, id, ok && (mode == "view" || mode == "edit") && projectVaultRecordID.MatchString(id)
}

func splitProjectSecretAddress(base string) (mode, id string, ok bool) {
	if arg, found := strings.CutPrefix(base, projectSecretsScreen+":"); found {
		return splitProjectSecretRecord(arg)
	}
	return "", "", false
}

func projectSecretRecordAddress(project, id, mode string) string {
	return projectSecretsScreen + ":" + mode + ":" + id + wikiScope(project)
}

func projectSecretDeadline(day string) string {
	if date, err := time.Parse(time.DateOnly, day); err == nil {
		return "Заменить до " + date.Format("02.01.2006")
	}
	return ""
}

func projectSecretDateField(day string) Field {
	return Field{Type: "date", Name: "replace_by", Label: "Заменить до", Value: day,
		Hint: "Необязательно"}
}

func (s *Server) projectSecretRecord(doc *Document, project, id, mode string) error {
	item, err := s.eng.Store().PersonalProjectItem(project, id)
	if err != nil {
		return err
	}
	kind := vaultKind(item.Kind)
	if kind == nil || kind.key == "ssh" {
		return store.ErrWorkAccess
	}
	doc.Heading, doc.Subheading = item.Title, kind.title
	doc.ToolbarActions = []Action{workGo(projectSecretsScreen+wikiScope(project), "К секретам проекта")}
	switch mode {
	case "view":
		edit := workGo(projectSecretRecordAddress(project, id, "edit"), "Изменить")
		edit.Style = "primary"
		doc.ToolbarActions = append(doc.ToolbarActions, edit)
		if change := projectSecretDeadline(item.ReplaceBy); change != "" {
			workRow(doc, change, "")
		}
		for _, field := range kind.fields {
			if item.Fields[field.key] == "" {
				continue
			}
			workRow(doc, field.label, "Скрыто", Action{
				Action: "$project_secret_reveal", Target: id + ":" + field.key,
				Label: "Показать", Confirm: "Показать скрытое поле в приложении на Mac?",
			})
		}
	case "edit":
		doc.ToolbarActions = []Action{workGo(projectSecretRecordAddress(project, id, "view"), "Отменить")}
		fields := []Field{
			{Type: "hidden", Name: "version", Value: strconv.FormatInt(item.Version, 10)},
			{Type: "text", Name: "title", Label: "Название", Value: item.Title},
			projectSecretDateField(item.ReplaceBy),
		}
		var load []Action
		for _, field := range kind.fields {
			input := Field{Type: "secure", Name: field.key, Label: field.label}
			if field.key == "body" {
				input.Type = "secure_multiline"
			}
			if item.Fields[field.key] != "" {
				input.Hint = "Оставьте пустым, чтобы сохранить текущее значение."
				load = append(load, Action{Action: "$project_secret_edit_value", Target: id + ":" + field.key,
					Label: "Загрузить в редактор: " + field.label, Confirm: "Разблокировать поле для редактирования на Mac?"})
			}
			fields = append(fields, input)
			if item.Fields[field.key] != "" && field.key != "body" && field.key != "password" {
				fields = append(fields, Field{Type: "toggle", Name: "clear_" + field.key, Label: "Очистить: " + field.label})
			}
		}
		form := workForm("project-secret-edit", "", projectSecretUpdateAction, id, "Сохранить", fields...)
		form.Actions = load
		doc.Components = append(doc.Components, form)
	}
	return nil
}

func (s *Server) projectSecretUpdate(r actionRequest, project, id string) (string, error) {
	version, err := strconv.ParseInt(r.Params["version"], 10, 64)
	if err != nil || version < 0 {
		return "", store.ErrPersonalItemConflict
	}
	item, err := s.eng.Store().PersonalProjectItem(project, id)
	if err != nil {
		return "", err
	}
	if item.Version != version {
		return "", store.ErrPersonalItemConflict
	}
	kind := vaultKind(item.Kind)
	if kind == nil || kind.key == "ssh" {
		return "", store.ErrWorkAccess
	}
	item.Title = strings.TrimSpace(r.Params["title"])
	if item.Title == "" || utf8.RuneCountInString(item.Title) > 120 {
		return "", errors.New("укажите название до 120 символов")
	}
	if replace, present := r.Params["replace_by"]; present {
		item.ReplaceBy = strings.TrimSpace(replace)
	}
	if item.Fields == nil {
		item.Fields = make(map[string]string)
	}
	for _, field := range kind.fields {
		value := r.Params[field.key]
		if len(value) > 65536 {
			return "", errors.New("слишком длинное поле")
		}
		if truthy(r.Params["clear_"+field.key]) {
			if value != "" || field.key == "password" || field.key == "body" {
				return "", errors.New("проверьте значения полей и отметки очистки")
			}
			delete(item.Fields, field.key)
		} else if value != "" {
			item.Fields[field.key] = value
		}
	}
	if err := s.eng.Store().UpdateProjectPersonalItem(project, id, version, item); err != nil {
		return "", err
	}
	return projectSecretRecordAddress(project, id, "view"), nil
}
