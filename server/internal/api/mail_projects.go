package api

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) unlinkedMail(doc *Document, tail string, limit int) error {
	if !strings.Contains(tail, "~") {
		tail += "~0~"
	}
	return s.deskMail(doc, mailClientScreen+"unlinked~"+tail, "", "", limit)
}

func (s *Server) projectRecommendation(doc *Document, m *store.Message, unlinked bool) error {
	st := s.eng.Store()
	projects, err := st.PersonalProjects()
	if err != nil {
		return err
	}
	files, err := st.MailProjectFiles(m.ID)
	if err != nil {
		return err
	}
	id, why := mailProjectHint(m.Subject, projects, files)
	title, label := "Без проекта", "Выбрать проект"
	for _, p := range projects {
		if id == p.ID {
			title = "Сёма предлагает проект «" + p.Name + "»"
			label = "Проверить связи"
		}
	}
	if id != "" || unlinked {
		doc.Components = append(doc.Components, Component{Type: "row", Style: "library-suggestion", Subtitle: title, Caption: why, Actions: []Action{{Action: "$goto", Target: mailClientScreen + "project~" + strconv.FormatInt(m.ID, 10), Label: label, Style: "primary"}}})
	}
	return nil
}

func projectSubject(raw string) string {
	if subject := strings.TrimSpace(mail.DecodeHeader(raw)); subject != "" {
		return subject
	}
	return "Без темы"
}

// Подсказка остаётся локальной. При нескольких совпадениях выбор за владельцем.
func mailProjectHint(subject string, projects []store.PersonalProject, files []store.MailProjectFile) (string, string) {
	linked := map[string]bool{}
	for _, f := range files {
		for _, id := range f.Projects {
			linked[id] = true
		}
	}
	subject = strings.ToLower(subject)
	var id, reason string
	for _, p := range projects {
		name := strings.ToLower(strings.TrimSpace(p.Name))
		switch {
		case linked[p.ID]:
			reason = "В этом проекте уже есть вложение из письма."
		case utf8.RuneCountInString(name) >= 3 && strings.Contains(subject, name):
			reason = "Название проекта встречается в теме письма."
		default:
			continue
		}
		if id != "" {
			return "", ""
		}
		id = p.ID
	}
	return id, reason
}

func (s *Server) mailProjectPage(doc *Document, tail string) error {
	id, err := strconv.ParseInt(tail, 10, 64)
	if !(doc.deskLive || doc.pwaLive) || err != nil || id <= 0 {
		return store.ErrMailProjectChanged
	}
	st := s.eng.Store()
	m, err := st.Message(id)
	if err != nil {
		return err
	}
	if m == nil || m.Direction == "out" || (m.Status != store.StatusHam && m.Status != store.StatusPending && m.Status != store.StatusInboxOK) {
		return store.ErrMailProjectChanged
	}
	projects, err := st.PersonalProjects()
	if err != nil {
		return err
	}
	doc.Heading = "Связать с проектом"
	doc.ToolbarActions = []Action{workGo("msg:"+tail, "К письму")}

	if len(projects) == 0 {
		workRow(doc, projectSubject(m.Subject), m.Account)
		workButtons(doc, workGo(personalScreen+"~manage", "Создать проект"))
		return nil
	}
	files, err := st.MailProjectFiles(id)
	if err != nil {
		return err
	}
	suggested, reason := mailProjectHint(mail.DecodeHeader(m.Subject), projects, files)
	project := pick("project", "Проект", suggested, "")
	project.OptionLabels = []string{"Выберите проект"}
	names := make(map[string]string)
	for _, p := range projects {
		names[p.ID] = p.Name
		project.Options = append(project.Options, p.ID)
		project.OptionLabels = append(project.OptionLabels, p.Name)
	}
	project.Hint = reason
	form := workForm("mail-project-"+tail, projectSubject(m.Subject), "desk_mail_link", tail, "Связать с проектом", project)
	form.Style = "library-link"
	form.Caption = m.Account + " · " + m.FromAddr
	form.Actions = []Action{workGo("msg:"+tail, "Отмена")}
	for _, f := range files {
		field := Field{Type: "toggle", Name: "file." + strconv.FormatInt(f.ID, 10), Label: f.Name, Value: "true"}
		if len(f.Projects) > 0 {
			var labels []string
			for _, pid := range f.Projects {
				labels = append(labels, names[pid])
			}
			field.Hint = "Уже в проектах · " + strings.Join(labels, ", ")
		}
		form.Fields = append(form.Fields, field)
	}
	message := Field{Type: "toggle", Name: "message", Label: "Письмо · " + projectSubject(m.Subject), Value: "true"}
	form.Fields = append(form.Fields, message, Field{Type: "toggle", Name: "library", Label: "Открыть документы проекта после привязки", Hint: "Все файлы останутся в едином хранилище. Копий не появится."})
	doc.Components = append(doc.Components, form)
	return nil
}

func (s *Server) mailProjectAction(req actionRequest) (string, error) {
	if !(req.desk || req.pwa) || !req.owner {
		return "", store.ErrMailProjectChanged
	}
	if req.Action == "desk_mail_unlink" {
		project, ok := strings.CutPrefix(req.Screen, hub+"summary@")
		kind, raw, _ := strings.Cut(req.Target, "~")
		id, err := strconv.ParseInt(raw, 10, 64)
		if !ok || project == "" || err != nil || id <= 0 {
			return "", store.ErrMailProjectChanged
		}
		return req.Screen, s.eng.Store().UnlinkProjectMaterial(project, kind, id)
	}
	id, err := req.one()
	if req.Action != "desk_mail_link" || req.Screen != mailClientScreen+"project~"+req.Target || err != nil || id <= 0 {
		return "", store.ErrMailProjectChanged
	}
	project := req.Params["project"]
	if project == "" {
		return "", fmt.Errorf("Выберите проект")
	}
	var files []int64
	for key, val := range req.Params {
		raw, ok := strings.CutPrefix(key, "file.")
		if !ok || val == "false" || val == "" {
			continue
		}
		file, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || file <= 0 || val != "true" {
			return "", store.ErrMailProjectChanged
		}
		files = append(files, file)
	}
	if err := s.eng.Store().LinkMailSelection(project, id, req.Params["message"] != "false", files); err != nil {
		return "", err
	}
	if req.Params["library"] == "true" {
		return hub + "files" + wikiScope(project), nil
	}
	return hub + "summary" + wikiScope(project), nil
}

func (s *Server) projectMailMaterials(doc *Document, project string) error {
	materials, err := s.eng.Store().ProjectMaterials(project)
	if err != nil || len(materials) == 0 {
		return err
	}
	section := Component{Type: "section", Title: "Почта и файлы"}
	for _, m := range materials {
		id := strconv.FormatInt(m.ID, 10)
		title, caption := m.Name, "Файл"
		open := Action{Action: "$file", Target: id, Label: "Открыть"}
		if m.Kind == "mail" {
			title, caption = projectSubject(m.Name), "Письмо · "+m.Account
			open = workGo("msg:"+id, "Открыть")
		}
		unlink := Action{Action: "desk_mail_unlink", Target: m.Kind + "~" + id, Label: "Отвязать", Confirm: "Отвязать от проекта? Оригинал и другие связи сохранятся."}
		section.Children = append(section.Children, Component{Type: "row", Subtitle: title, Caption: caption, Actions: []Action{open, unlink}})
	}
	doc.Components = append(doc.Components, section)
	return nil
}
