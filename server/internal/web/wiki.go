package web

import (
	"bytes"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"html/template"
)

// Не включаем HTML пользователя и не загружаем картинки по внешним адресам.
func wikiMarkdown(body string) template.HTML {
	md := goldmark.New(goldmark.WithExtensions(extension.TaskList, extension.Table))
	raw := []byte(body)
	tree := md.Parser().Parse(text.NewReader(raw))
	var unsafeNodes []ast.Node
	ast.Walk(tree, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		if in && (n.Kind() == ast.KindImage || n.Kind() == ast.KindHTMLBlock || n.Kind() == ast.KindRawHTML) {
			unsafeNodes = append(unsafeNodes, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range unsafeNodes {
		if n.Kind() == ast.KindImage {
			n.Parent().RemoveChild(n.Parent(), n)
		} else {
			n.Parent().ReplaceChild(n.Parent(), n, ast.NewString(n.Text(raw)))
		}
	}
	var b bytes.Buffer
	if md.Renderer().Render(&b, raw, tree) != nil {
		return template.HTML(template.HTMLEscapeString(body))
	}
	return template.HTML(b.String())
}
