package api

import "strings"

func (s *Server) developmentSection() (Component, error) {
	section := Component{Type: "section", ID: "development-access", Collapsed: true, Title: "Обмен заметками разработки"}
	rules, err := s.eng.DevelopmentRules()
	if err != nil {
		return section, err
	}
	for _, r := range rules {
		var rights []string
		if r.Process {
			rights = append(rights, "обработка")
		}
		if r.Import {
			rights = append(rights, "приём")
		}
		if r.Export {
			rights = append(rights, "передача текста")
		}
		section.Children = append(section.Children, Component{Type: "row", Title: r.Client + " · " + r.Path, Caption: r.Agent + " · " + r.Peer + " · " + strings.Join(rights, ", "), Actions: []Action{{Action: "revoke_development_rule", Target: r.ID(), Label: "Отозвать"}}})
	}
	section.Children = append(section.Children, Component{Type: "form", ID: "development-grant", Title: "Разрешить обмен для проекта",
		Fields: []Field{
			{Type: "text", Name: "agent", Label: "Имя агента на этом устройстве"},
			{Type: "text", Name: "client", Label: "Клиент разработки", Hint: "Как на экране «Память», например Codex"},
			{Type: "text", Name: "path", Label: "Папка проекта на компьютере"},
			{Type: "text", Name: "peer", Label: "Отпечаток другого Сёмы", Hint: "64 символа из команды semaagent -development-list"},
			{Type: "toggle", Name: "process", Label: "Обрабатывать запросы проекта"},
			{Type: "toggle", Name: "import", Label: "Принимать заметки другого Сёмы"},
			{Type: "toggle", Name: "export", Label: "Передавать текст заметок", Hint: "Передаётся текст после фильтра секретов. Разрешайте только для доверенного получателя и разрешённых данных."},
		}, Submit: &Action{Action: "add_development_rule", Label: "Разрешить"}})
	return section, nil
}
