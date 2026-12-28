package api

import (
	"slices"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func (s *Server) pwaRoleAssignments(rows []Component, label func(string) string, cards []engine.ModelCard) ([]Component, []Component) {
	var speech, vision, assignments, remaining []Component
	var trust Component
	s.speechFine(func(block Component) { speech = block.Children })
	s.serviceRoles(func(block Component) {
		if block.ID != "service-roles" {
			remaining = append(remaining, block)
			return
		}
		var legacy []Component
		for _, row := range block.Children {
			switch {
			case row.ID == "image-model":
				drawing := s.imageAssignment(row, label, cards)
				if len(row.Selects) > 0 {
					row.ID, row.Subtitle = "", "Автоматический выбор fal.ai"
					drawing.Children = []Component{row}
				}
				assignments = append(assignments, drawing)
			case len(row.Actions) == 1 && row.Actions[0].Action == "toggle_embed_trust":
				trust = row
			case len(row.Selects) == 0:
				legacy = append(legacy, row)
			default:
				field := row.Selects[0]
				switch field.Action.Action {
				case "save_vision_model":
					// The main model of “Чтение картинок” already edits this role.
				case "save_ocr_engine", "save_no_text":
					vision = append(vision, row)
				case "save_embed_model":
					row.ID = "embed-model"
					field = s.vectorAssignment(field, label, cards)
					field.Label = "Модель эмбеддингов"
					primary := Cell{Select: &field}
					if len(field.Options) == 0 {
						primary = Cell{Action: Action{Action: "$goto", Target: entityAddr(modelsScreen, modelsNew, ""), Label: "Добавить модель"}}
					} else if !slices.Contains(field.Options, field.Value) {
						field.Value = ""
					}
					row.Cells = []Cell{primary, {Text: "—"}, {Text: "—"}, {Text: "—"}}
					row.Selects = nil
					assignments = append(assignments, row)
				default:
					legacy = append(legacy, row)
				}
			}
		}
		if len(legacy) > 0 {
			block.Children = legacy
			remaining = append(remaining, block)
		}
	}, label, false)
	for i := range rows {
		switch rows[i].ID {
		case roleRowID(engine.RoleTranscribe):
			rows[i].Children = speech
		case roleRowID(engine.RoleVision):
			rows[i].Children = vision
		}
	}
	for i := range assignments {
		if assignments[i].ID == "embed-model" && trust.Subtitle != "" {
			assignments[i].Children = []Component{trust}
		}
	}
	return append(rows, assignments...), remaining
}
