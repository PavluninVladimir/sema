package api

import (
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"strings"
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
			primary := Cell{Text: "Подключите fal.ai"}
			if choices := s.eng.ImageChoices(); len(choices) > 0 {
				model, _, pinned := s.eng.RememberedImageModel()
				value := choices[0]
				if pinned {
					value = model.Endpoint
				}
				primary = Cell{Select: &Select{Name: "value", Options: choices, Value: value, Action: Action{Action: "set_image_model"}}}
			} else if len(row.Actions) > 0 {
				primary = Cell{Action: row.Actions[0]}
			}
			row.Cells = []Cell{primary, {Text: "—"}, {Text: "—"}, {Text: "—"}}
			if len(row.Actions) > 0 || len(row.Selects) > 0 {
				row.Children = []Component{{Type: "row", Subtitle: "Автоматический подбор", Caption: row.Caption, Actions: row.Actions, Selects: row.Selects}}
			}
			row.Actions = nil
			row.Selects = nil
			extra = append(extra, row)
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
			if trust.Subtitle != "" {
				row.Children = []Component{trust}
			}
		}
		row.Cells = []Cell{{Select: &sel}, {Text: "—"}, {Text: "—"}, {Text: "—"}}
		row.Selects = nil
		extra = append(extra, row)
	}
	// ASR и векторные модели не должны подменять основной чат.
	text := []string{}
	for _, card := range cards {
		if card.Gone || card.Type == "cli" && (card.BaseURL == "pi" || card.BaseURL == "codex") && card.Model == card.BaseURL || speechOnly(card.Model) || embeddingOnly(card.Model) {
			continue
		}
		text = append(text, label(card.Name))
	}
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
func speechOnly(id string) bool {
	id = strings.ToLower(id)
	return strings.Contains(id, "-asr") || strings.Contains(id, "whisper") || strings.Contains(id, "transcribe") || strings.HasPrefix(id, "asr-")
}
func embeddingOnly(id string) bool {
	id = strings.ToLower(id)
	return strings.Contains(id, "embed") || strings.Contains(id, "bge-") || strings.HasPrefix(id, "e5-")
}
