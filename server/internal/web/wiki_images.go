package web

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"html/template"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

const (
	wikiImageMaxBytes  = 8 << 20
	wikiImagePageBytes = 16 << 20
	wikiImageMaxSide   = 8192
	wikiImageMaxPixels = 12_000_000
	wikiImageMaxCount  = 24
)

type wikiImages struct {
	count int
	total int
}

func (r *wikiImages) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, r.render)
}

func (r *wikiImages) render(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	node := n.(*ast.Image)
	destination := string(node.Destination)
	alt := template.HTMLEscapeString(html.UnescapeString(wikiImagePreview(string(node.Text(source)))))
	if r.count >= wikiImageMaxCount {
		_, err := w.WriteString(alt)
		return ast.WalkSkipChildren, err
	}
	mime, payload, width, height, size := decodeWikiImage(destination, wikiImagePageBytes-r.total)
	if size == 0 {
		_, err := w.WriteString(alt)
		return ast.WalkSkipChildren, err
	}
	r.count++
	r.total += size
	// Тип известен из белого списка, payload прошёл строгую проверку base64.
	_, err := fmt.Fprintf(w, `<img class="wiki-inline-image" src="data:image/%s;base64,%s" alt="%s" width="%d" height="%d" loading="lazy" decoding="async">`, mime, payload, alt, width, height)
	return ast.WalkSkipChildren, err
}

func decodeWikiImage(destination string, remaining int) (mime, payload string, width, height, size int) {
	header, data, ok := strings.Cut(destination, ",")
	switch strings.ToLower(header) {
	case "data:image/jpeg;base64":
		mime = "jpeg"
	case "data:image/png;base64":
		mime = "png"
	default:
		return "", "", 0, 0, 0
	}
	// Сначала ограничиваем вход, включая padding; затем проверяем сам формат.
	limit := min(wikiImageMaxBytes, remaining)
	if !ok || data == "" || limit <= 0 || len(data) > base64.StdEncoding.EncodedLen(limit) || strings.ContainsAny(data, "\r\n") {
		return "", "", 0, 0, 0
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(data)
	if err != nil || len(raw) > limit {
		return "", "", 0, 0, 0
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != mime || cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > wikiImageMaxSide || cfg.Height > wikiImageMaxSide || cfg.Width*cfg.Height > wikiImageMaxPixels {
		return "", "", 0, 0, 0
	}
	return mime, data, cfg.Width, cfg.Height, len(raw)
}

var (
	wikiInlineImage = regexp.MustCompile(`(?i)!\[([^\]\r\n]*)\]\(<?data:image/[^\s,<>)]{1,100};base64,[A-Za-z0-9+/=_-]*>?\)`)
	wikiImageData   = regexp.MustCompile(`(?i)data:image/[^\s,<>)]{1,100};base64,[A-Za-z0-9+/=_-]*`)
)

func wikiImagePreview(value string) string {
	value = wikiInlineImage.ReplaceAllString(value, "$1")
	return wikiImageData.ReplaceAllString(value, "")
}

func wikiRowCaption(b Block) string {
	route := "tasks:personal~wiki:view:"
	if strings.HasPrefix(b.GoTo, route) {
		return wikiImagePreview(b.Caption)
	}
	for _, btn := range b.Buttons {
		if btn.Action == "$goto" && strings.HasPrefix(btn.Target, route) {
			return wikiImagePreview(b.Caption)
		}
	}
	return b.Caption
}
