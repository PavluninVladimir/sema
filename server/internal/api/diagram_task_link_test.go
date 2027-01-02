package api

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestDiagramTaskRowReference(t *testing.T) {
	const details = "Объект схемы на странице\n\nСвязь со схемой\n{\"page\":\"p\",\"diagram\":\"d\",\"object\":\"b\"}"
	id := diagramTaskRowID("p", "t", details+"\nТекст задачи")
	encoded, ok := strings.CutPrefix(id, "diagram-task:t:")
	ref, err := base64.RawURLEncoding.DecodeString(encoded)
	if !ok || err != nil || string(ref) != `{"page":"p","diagram":"d","object":"b"}` {
		t.Fatalf("строка привязки: %s (%v)", id, err)
	}
	for _, details := range []string{
		"Произвольный текст",
		strings.Replace(details, `"page":"p"`, `"page":"другая"`, 1),
		strings.Replace(details, `"object":"b"`, `"object":""`, 1),
	} {
		if diagramTaskRowID("p", "t", details) != "" {
			t.Fatalf("неверная привязка показана: %s", details)
		}
	}
}
