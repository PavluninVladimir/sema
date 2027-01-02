package api

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Дело и страница соединяются штатной транзакцией. Для панели объекта
// возвращаем только привязку из описания уже связанного дела.
func diagramTaskRowID(page, task, details string) string {
	_, tail, ok := strings.Cut(details, "\n\nСвязь со схемой\n")
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(tail, "\n")
	if len(line) > 2048 {
		return ""
	}
	var ref struct {
		Page    string `json:"page"`
		Diagram string `json:"diagram"`
		Object  string `json:"object"`
	}
	if json.Unmarshal([]byte(line), &ref) != nil || ref.Page != page || ref.Diagram == "" || ref.Object == "" {
		return ""
	}
	encoded, err := json.Marshal(ref)
	if err != nil {
		return ""
	}
	return "diagram-task:" + task + ":" + base64.RawURLEncoding.EncodeToString(encoded)
}
