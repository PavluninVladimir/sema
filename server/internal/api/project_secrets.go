package api

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const projectSecretsScreen = hub + "secrets"
const projectSecretCreateScreen = projectSecretsScreen + ":create"
const projectSecretCreateAction = "knowledge_project_secret_create"

func isProjectSecretsScreen(screen string) bool {
	screen, _ = splitHighlight(screen)
	base, _, _ := strings.Cut(screen, "@")
	return base == projectSecretsScreen || strings.HasPrefix(base, projectSecretsScreen+":")
}

func (s *Server) projectSecretsPage(doc *Document, project, mode string) error {
	if !doc.deskLive || doc.delegated || project == "" {
		return store.ErrWorkAccess
	}
	if mode == "create" {
		return s.projectSecretCreateForm(doc, project)
	}
	if viewMode, id, ok := splitProjectSecretRecord(mode); ok {
		return s.projectSecretRecord(doc, project, id, viewMode)
	}
	if mode != "" && mode != "choose" {
		return store.ErrWorkAccess
	}
	choose := mode == "choose"
	items, err := s.eng.Store().ProjectSecrets(project, !choose)
	if err != nil {
		return err
	}
	scope := wikiScope(project)
	doc.Heading = "Секреты проекта"
	doc.ToolbarActions = []Action{
		workGo(hub+"summary"+scope, "К проекту"),
		workGo(projectSecretCreateScreen+scope, "Создать пароль"),
		workGo(projectSecretsScreen+":choose"+scope, "Привязать запись"),
	}
	if choose {
		doc.Heading = "Выбрать запись из хранилища"
		doc.ToolbarActions = []Action{workGo(projectSecretsScreen+scope, "К секретам проекта")}
	}
	if len(items) == 0 {
		title := "Нет привязанных записей"
		if choose {
			title = "Нет записей для привязки"
		}
		workRow(doc, title, "")
	}
	for _, item := range items {
		target := entityAddr(secretsScreen, item.ID, "")
		kind := engine.SecretKindTitle(item.Kind)
		if item.Personal {
			target = projectSecretRecordAddress(project, item.ID, "view")
			if typ := vaultKind(item.Kind); typ != nil {
				kind = typ.title
			} else {
				kind = "Личная запись"
			}
		}
		if date := projectSecretDeadline(item.ReplaceBy); date != "" {
			kind += " · " + date
		}
		if choose {
			workRow(doc, item.Title, kind, workButton("Привязать", "project_secret_link", item.ID))
		} else {
			workRow(doc, item.Title, kind, workGo(target, "Открыть в хранилище"), workButton("Отвязать", "project_secret_unlink", item.ID))
		}
	}
	return nil
}

func (s *Server) projectSecretAction(r actionRequest) (string, error) {
	base, project, _ := strings.Cut(r.Screen, "@")
	if r.Action == projectSecretUpdateAction {
		mode, id, ok := splitProjectSecretAddress(base)
		if !r.owner || !r.desk || !ok || mode != "edit" || project == "" || id != r.Target {
			return "", store.ErrWorkAccess
		}
		return s.projectSecretUpdate(r, project, id)
	}
	if r.Action == projectSecretCreateAction {
		if !r.owner || !r.desk || base != projectSecretCreateScreen || project == "" || project != r.Target {
			return "", store.ErrWorkAccess
		}
		return s.projectSecretCreate(r, project)
	}
	link := r.Action == "knowledge_project_secret_link"
	expected := projectSecretsScreen
	if link {
		expected += ":choose"
	}
	if !r.owner || !r.desk || base != expected || project == "" || r.Target == "" {
		return "", store.ErrWorkAccess
	}
	if err := s.eng.Store().SetProjectSecret(project, r.Target, link); err != nil {
		return "", err
	}
	return projectSecretsScreen + wikiScope(project), nil
}

func (s *Server) projectSecretCreateForm(doc *Document, project string) error {
	name, err := s.eng.Store().ProjectSecretTitle(project)
	if err != nil {
		return err
	}
	doc.Heading, doc.Subheading = name, "Создать пароль"
	doc.ToolbarActions = []Action{workGo(projectSecretsScreen+wikiScope(project), "К секретам проекта")}
	doc.Components = append(doc.Components, workForm("project-secret-create", "", projectSecretCreateAction, project, "Сохранить",
		Field{Type: "text", Name: "title", Label: "Название"},
		Field{Type: "secure", Name: "login", Label: "Логин", Hint: "Необязательно"},
		Field{Type: "secure", Name: "password", Label: "Пароль"},
		Field{Type: "secure", Name: "url", Label: "Сайт", Hint: "Необязательно"},
		projectSecretDateField(""),
	))
	return nil
}

func (s *Server) projectSecretCreate(req actionRequest, project string) (string, error) {
	title := strings.TrimSpace(req.Params["title"])
	if title == "" || utf8.RuneCountInString(title) > 120 {
		return "", errors.New("укажите название до 120 символов")
	}
	if strings.TrimSpace(req.Params["password"]) == "" {
		return "", errors.New("укажите пароль")
	}
	item := store.PersonalItem{Kind: "login", Title: title, ReplaceBy: strings.TrimSpace(req.Params["replace_by"]), Fields: make(map[string]string)}
	for _, key := range []string{"login", "password", "url"} {
		value := req.Params[key]
		if len(value) > 65536 {
			return "", errors.New("слишком длинное поле")
		}
		if value != "" {
			item.Fields[key] = value
		}
	}
	if err := s.eng.Store().AddProjectPersonalItem(project, item); err != nil {
		return "", err
	}
	return projectSecretsScreen + wikiScope(project), nil
}
