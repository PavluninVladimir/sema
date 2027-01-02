package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func projectOverviewDetails(values ...string) string {
	var parts []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " · ")
}

func projectOverviewFact(label, value string) string {
	if value = strings.TrimSpace(value); value != "" {
		return label + " · " + value
	}
	return ""
}

func projectCountsSection(counts store.ProjectOverviewCounts) Component {
	parts := make([]string, 0, len(counts.Formats))
	for _, count := range counts.Formats {
		format := count.Format
		switch format {
		case "DOC", "DOCX", "DOCM", "DOT", "DOTX", "DOTM":
			format = "Word (" + format + ")"
		case "XLS", "XLSX", "XLSM", "XLSB", "XLT", "XLTX", "XLTM":
			format = "Excel (" + format + ")"
		}
		parts = append(parts, fmt.Sprintf("%s · %d", format, count.Count))
	}
	return Component{Type: "section", Title: "Материалы проекта", Children: []Component{
		{Type: "row", Subtitle: "Задачи", Caption: strconv.Itoa(counts.Tasks)},
		{Type: "row", Subtitle: "Документы", Caption: strconv.Itoa(counts.Documents), Detail: strings.Join(parts, "  |  ")},
		{Type: "row", Subtitle: "Страницы Вики", Caption: strconv.Itoa(counts.WikiPages)},
	}}
}
