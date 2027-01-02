package web

import (
	"bytes"
	"html/template"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// HTML пользователя показываем текстом, картинки проверяем локально.
func wikiMarkdown(body string) template.HTML {
	md := goldmark.New(
		goldmark.WithExtensions(extension.TaskList, extension.Table),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(&wikiImages{}, 500))),
	)
	raw := []byte(body)
	tree := md.Parser().Parse(text.NewReader(raw))
	var unsafeNodes []ast.Node
	ast.Walk(tree, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		if in && (n.Kind() == ast.KindHTMLBlock || n.Kind() == ast.KindRawHTML) {
			unsafeNodes = append(unsafeNodes, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range unsafeNodes {
		n.Parent().ReplaceChild(n.Parent(), n, ast.NewString(n.Text(raw)))
	}
	var b bytes.Buffer
	if md.Renderer().Render(&b, raw, tree) != nil {
		return template.HTML(template.HTMLEscapeString(wikiImagePreview(body)))
	}
	return template.HTML(b.String())
}
