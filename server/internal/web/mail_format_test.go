package web

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestMailEditorPreservesTextAndEscapesSignatures(t *testing.T) {
	const body = "\n\nПисьмо 😀 </textarea><img src=x onerror=alert(0)>"
	const signature = `{"name":"Работа\"","text":"</option><img onerror=alert(0)>"}`
	const controls = `{"runs":[{"start":2,"end":14,"mask":1}]}`
	account := Field{Kind: "picker", Name: "account", Options: []string{"work", "other"}, Signatures: []string{signature, ""}}
	message := Field{Kind: "textarea", Name: "body", Value: body, AnchorID: "mail-editor-body", Label: "Текст"}
	screen := Screen{Addr: "mail-client:new", Blocks: []Block{{Kind: "форма", Style: "mail-compose", Fields: []Field{
		account, message, {Kind: "mail-format", Name: "format", Value: controls}, {Kind: "mail-format", Name: "signature", Value: signature},
	}}}}
	doc := renderDeskShellTestScreen(t, screen)
	var text, offered, stored, format string
	var toolbar, preview, unexpectedHTML bool
	visitDeskShellTestNodes(doc, func(n *html.Node) {
		switch n.Data {
		case "textarea":
			if deskShellTestAttr(n, "name") == "body" && n.FirstChild != nil {
				text = n.FirstChild.Data
			}
		case "option":
			if deskShellTestAttr(n, "value") == "work" {
				offered = deskShellTestAttr(n, "data-mail-signature")
			}
		case "input":
			if deskShellTestAttr(n, "type") == "hidden" {
				switch deskShellTestAttr(n, "name") {
				case "format":
					format = deskShellTestAttr(n, "value")
				case "signature":
					stored = deskShellTestAttr(n, "value")
				}
			}
		case "img":
			unexpectedHTML = true
		}
		for _, attr := range n.Attr {
			toolbar = toolbar || attr.Key == "data-mail-format-tools"
			preview = preview || attr.Key == "data-mail-format-preview"
		}
	})
	if text != body || offered != signature || stored != signature || format != controls || !toolbar || !preview || unexpectedHTML {
		t.Fatalf("редактор изменил или интерпретировал данные: текст=%q подпись=%q/%q формат=%q панель=%t предпросмотр=%t тег=%t",
			text, offered, stored, format, toolbar, preview, unexpectedHTML)
	}
	account.Signatures = nil
	screen.Blocks[0].Fields = []Field{account, message}
	plain, err := Render(screen)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"data-mail-format-tools", "data-mail-format-preview", "data-mail-signature"} {
		if strings.Contains(string(plain), marker) {
			t.Errorf("обычная форма содержит %q", marker)
		}
	}
}
