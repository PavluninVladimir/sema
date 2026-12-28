package api

import (
	"slices"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

// Конкретные назначения в одной таблице. Дополнительные параметры принадлежат
// строке, поэтому сохраняют штатные действия, подтверждения и проверку прав.
func (s *Server) deskAssignments(doc *Document, rows []Component, label func(string) string, cards []engine.ModelCard) []Component {
	var settings []Component
	s.serviceRoles(func(c Component) {
		if c.ID == "service-roles" {
			settings = c.Children
		} else {
			doc.Components = append(doc.Components, c)
		}
	}, label, doc.offline)
	var speech []Component
	s.speechFine(func(c Component) {
		if doc.pwaLive {
			// В HTML формы содержат собственные имена полей и кнопку сохранения.
			speech = c.Children
			return
		}
		for _, form := range c.Children {
			if len(form.Fields) != 1 || form.Submit == nil {
				continue
			}
			f := form.Fields[0]
			row := toolRow(f.Label, "", &Select{Name: f.Name, Options: f.Options, Value: f.Value, Action: *form.Submit})
			row.ID = form.ID
			if row.ID == "speech-outside" {
				row.Caption = "Только мои — голосовые из вашего чата с Сёмой и загруженные вами записи. Доверенная модель может распознавать все записи."
			}
			speech = append(speech, row)
		}
	})
	byID := map[string]*Component{}
	// Дополняем элементы до append, чтобы ссылки не переживали рост среза.
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	if r := byID[roleRowID(engine.RoleTranscribe)]; r != nil {
		r.Children = speech
		r.Caption = "Распознаёт голосовые сообщения и аудиофайлы"
		if len(doc.OptionSets["слышащие"]) < 2 {
			r.Caption = "Подключите модель распознавания речи и обновите список моделей провайдера."
		}
	}
	var extra []Component
	var trust Component
	for _, row := range settings {
		if row.Subtitle == "Доверие эмбеддеру" {
			trust = row
		}
	}
	for _, row := range settings {
		if row.ID == "image-model" {
			drawing := s.imageAssignment(row, label, cards)
			if len(row.Selects) > 0 {
				row.ID, row.Subtitle = "", "Автоматический выбор fal.ai"
				drawing.Children = []Component{row}
			}
			extra = append(extra, drawing)
			continue
		}
		if len(row.Selects) == 0 {
			continue
		}
		sel := row.Selects[0]
		switch sel.Action.Action {
		case "save_vision_model":
			continue // Уже есть «Чтение картинок».
		case "save_ocr_engine", "save_no_text":
			if r := byID[roleRowID(engine.RoleVision)]; r != nil {
				r.Children = append(r.Children, row)
				continue
			}
		case "save_embed_model":
			row.ID = "embed-model"
			sel = s.vectorAssignment(sel, label, cards)
			if trust.Subtitle != "" {
				row.Children = []Component{trust}
			}
		}
		row.Cells = []Cell{{Select: &sel}, {Text: "—"}, {Text: "—"}, {Text: "—"}}
		if row.ID == "embed-model" {
			if len(sel.Options) == 0 {
				row.Cells[0] = Cell{Action: Action{Action: "$goto", Target: entityAddr(modelsScreen, modelsNew, ""), Label: "Добавить модель"}}
			} else if !slices.Contains(sel.Options, sel.Value) {
				sel.Value = ""
			}
		}
		if sel.Action.Action == "save_settings" && sel.Name == "provider" {
			row.ID = "default-model"
			row.Cells[1] = Cell{Select: &Select{Name: "value", Value: label(s.eng.DefaultSpare()), OptionsRef: "резерв по умолчанию", Action: Action{Action: "set_default_spare"}}}
		}
		row.Selects = nil
		extra = append(extra, row)
	}
	// ASR и векторные модели не должны подменять основной чат.
	text := []string{}
	reserve := []string{"нет"}
	active := s.eng.ActiveProvider()
	for _, card := range cards {
		if card.Gone || !engine.TextCandidate(card.Type, card.BaseURL, card.Model) {
			continue
		}
		text = append(text, label(card.Name))
		if card.Name != active {
			reserve = append(reserve, label(card.Name))
		}
	}
	extra = append(extra, s.decisionAssignment(text, label))
	doc.OptionSets["резерв по умолчанию"] = reserve
	doc.OptionSets["модели"] = text
	doc.OptionSets["запасные"] = append([]string{"нет"}, text...)
	// The provider default always needs a model. Individual roles can be cleared.
	for i := range rows {
		if len(rows[i].Cells) > 0 {
			if sel := rows[i].Cells[0].Select; sel != nil && sel.Action.Action == "set_role_model" && sel.OptionsRef == "модели" {
				sel.OptionsRef = "запасные"
			}
		}
	}
	return append(rows, extra...)
}

func (s *Server) imageAssignment(row Component, label func(string) string, cards []engine.ModelCard) Component {
	var choices []string
	for _, c := range cards {
		if !c.Gone && engine.CompatibleImage(c.Type, c.BaseURL, c.Model) {
			choices = append(choices, label(c.Name))
		}
	}
	connection := s.eng.ImageConnection()
	value := label(connection)
	fal := s.eng.ImageChoices()
	action, suffix := "choose_image_connection", " · fal.ai"
	// Сохраняем контракт Desk для установок с единственным провайдером fal.
	if len(choices) == 0 && len(fal) > 0 && connection == "" {
		action, suffix = "set_image_model", ""
	}
	if len(fal) > 0 {
		for _, id := range fal {
			choices = append(choices, id+suffix)
		}
		if connection == "" {
			m, _, pinned := s.eng.RememberedImageModel()
			value = fal[0] + suffix
			if pinned {
				value = m.Endpoint + suffix
			}
		}
	}
	row.Caption = "Создание изображений по описанию"
	row.Actions = nil
	row.Selects = nil
	primary := Cell{Select: &Select{Name: "value", Options: choices, Value: value, Action: Action{Action: action}}}
	if len(choices) == 0 {
		primary = Cell{Action: Action{Action: "$goto", Target: entityAddr(modelsScreen, modelsNew, ""), Label: "Добавить модель"}}
	}
	row.Cells = []Cell{primary, {Text: "—"}, {Text: "—"}, {Text: "—"}}
	return row
}

func (s *Server) vectorAssignment(sel Select, label func(string) string, cards []engine.ModelCard) Select {
	sel.Action.Confirm = "При смене модели или сервера Сёма пересчитает поисковый индекс. Продолжить?"
	sel.Action.Action = "choose_vector_connection"
	connection := s.eng.VectorConnection()
	var options []string
	for _, c := range cards {
		if !c.Gone && engine.LocalVectorModel(c.Type, c.BaseURL, c.Model) {
			options = append(options, label(c.Name))
			if connection == c.Name {
				sel.Value = label(c.Name)
			}
		}
	}
	if connection == "" && s.eng.EmbedBaseURL() != "" {
		for _, id := range sel.Options {
			if id == "" {
				continue
			}
			options = append(options, id+" · Сервер эмбеддингов")
			if id == s.eng.EmbedModel() {
				sel.Value = id + " · Сервер эмбеддингов"
			}
		}
	}
	sel.Options = options
	return sel
}
