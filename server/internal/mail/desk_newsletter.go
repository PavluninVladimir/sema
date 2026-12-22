package mail

import (
	"encoding/base64"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
)

// Parse only individual declarations we can reconstruct. CSS functions, escapes,
// selectors, resource URLs, custom properties and positioning are never copied.
var (
	deskColor  = regexp.MustCompile(`^(?:#[0-9a-f]{3}|#[0-9a-f]{6}|black|white|navy|blue|red|green|gray|grey|orange|purple|transparent)$`)
	deskRGB    = regexp.MustCompile(`^rgb\( *([0-9]{1,3}) *, *([0-9]{1,3}) *, *([0-9]{1,3}) *\)$`)
	deskLength = regexp.MustCompile(`^([0-9]{1,4}(?:\.[0-9]{1,2})?)(px|pt|em|rem|cm|mm|in|%)?$`)
)

func letterColor(v string) string {
	if deskColor.MatchString(v) {
		return v
	}
	if rgb := deskRGB.FindStringSubmatch(v); rgb != nil {
		for _, n := range rgb[1:] {
			if x, _ := strconv.Atoi(n); x > 255 {
				return ""
			}
		}
		return v
	}
	return ""
}
func letterLength(v string, limit float64) string {
	m := deskLength.FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	x, _ := strconv.ParseFloat(m[1], 64)
	switch m[2] {
	case "em", "rem":
		x *= 16
	case "pt":
		x *= 4.0 / 3
	case "in":
		x *= 96
	case "mm":
		x *= 96 / 25.4
	case "cm":
		x *= 96 / 2.54
	case "%":
		if x > 100 {
			return ""
		}
		return v
	case "":
		v += "px"
	}
	if x > limit {
		return ""
	}
	return v
}
func letterStyle(k, v string) string {
	switch k {
	case "color", "background-color":
		return letterColor(v)
	case "font-weight":
		if v == "normal" || v == "bold" || len(v) == 3 && v[0] >= '1' && v[0] <= '9' && v[1:] == "00" {
			return v
		}
	case "line-height":
		if number, err := strconv.ParseFloat(v, 64); err == nil && number >= 1 && number <= 3 && deskLength.MatchString(v) {
			return v
		}
		if n := letterLength(v, 80); n != "" && n != "0px" {
			return n
		}
	case "border", "border-top", "border-right", "border-bottom", "border-left":
		fields := strings.Fields(v)
		if len(fields) == 3 && (fields[1] == "solid" || fields[1] == "dotted" || fields[1] == "dashed") {
			if w, col := letterLength(fields[0], 8), letterColor(fields[2]); w != "" && !strings.HasSuffix(w, "%") && col != "" {
				return w + " " + fields[1] + " " + col
			}
		}
	case "font-style":
		if v == "italic" || v == "normal" {
			return v
		}
	case "font-size":
		return letterLength(v, 48)
	case "font-family":
		for _, font := range strings.Split(v, ",") {
			switch f := strings.Trim(strings.TrimSpace(font), "'\""); f {
			case "arial", "calibri", "aptos", "segoe ui", "helvetica", "verdana", "georgia", "tahoma", "times new roman", "courier new", "serif", "sans-serif", "monospace":
				return f
			}
		}
	case "text-align":
		if v == "left" || v == "center" || v == "right" || v == "justify" {
			return v
		}
	case "vertical-align":
		if v == "top" || v == "middle" || v == "bottom" || v == "baseline" {
			return v
		}
	case "text-decoration":
		if v == "underline" || v == "line-through" || v == "none" {
			return v
		}
	case "border-collapse":
		if v == "collapse" || v == "separate" {
			return v
		}
	case "display":
		if v == "block" || v == "inline-block" || v == "flex" || v == "inline-flex" || v == "inline-table" {
			return v
		}
	case "flex-wrap":
		if v == "wrap" {
			return v
		}
	case "align-items":
		if v == "center" || v == "flex-start" || v == "flex-end" || v == "baseline" || v == "stretch" {
			return v
		}
	case "justify-content":
		if v == "center" || v == "space-between" || v == "space-around" || v == "space-evenly" || v == "flex-start" || v == "flex-end" {
			return v
		}
	case "flex-direction":
		if v == "row" || v == "column" {
			return v
		}
	case "float":
		if v == "left" || v == "right" || v == "none" {
			return v
		}
	case "clear":
		if v == "left" || v == "right" || v == "both" {
			return v
		}
	case "gap", "row-gap", "column-gap":
		if length := letterLength(v, 48); !strings.HasSuffix(length, "%") {
			return length
		}
	case "width", "max-width":
		return letterLength(v, 1280)
	case "margin", "margin-top", "margin-bottom", "margin-right", "margin-left", "padding", "padding-left", "padding-right", "padding-top", "padding-bottom", "border-radius":
		values := strings.Fields(v)
		if len(values) > 4 {
			return ""
		}
		for i, s := range values {
			if s == "auto" && strings.HasPrefix(k, "margin") {
				continue
			}
			values[i] = letterLength(s, 64)
			if strings.HasPrefix(k, "padding") && strings.HasSuffix(values[i], "%") {
				n, err := strconv.ParseFloat(strings.TrimSuffix(values[i], "%"), 64)
				if err == nil && n <= 12 {
					continue
				}
			}
			if values[i] == "" || strings.HasSuffix(values[i], "%") {
				return ""
			}
		}
		return strings.Join(values, " ")
	}
	return ""
}

func letterLink(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 4096 || strings.ContainsAny(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	// A fragment cannot cause even speculative DNS lookups in the reader.
	return "about:blank#desk-link-" + base64.StdEncoding.EncodeToString([]byte(u.String()))
}

// Две соседние таблицы align=left/right в письме обтекают друг друга.
// У одиночной таблицы сохраняем поля, чтобы текст под ней не обтекал её.
func adjacentLetterTable(n *xhtml.Node) bool {
	for _, step := range []func(*xhtml.Node) *xhtml.Node{
		func(t *xhtml.Node) *xhtml.Node { return t.PrevSibling },
		func(t *xhtml.Node) *xhtml.Node { return t.NextSibling },
	} {
		for other := step(n); other != nil; other = step(other) {
			if other.Type == xhtml.CommentNode || other.Type == xhtml.TextNode && strings.TrimSpace(other.Data) == "" {
				continue
			}
			if other.Type == xhtml.ElementNode && other.Namespace == "" && other.Data == "table" {
				return true
			}
			break
		}
	}
	return false
}

func letterAttrs(n *xhtml.Node) (string, bool) {
	var attrs, css strings.Builder
	add := func(k, v string) {
		if css.Len() > 1024 {
			return
		}
		v = letterStyle(k, v)
		if v != "" {
			// WebKit can ignore max-width on fixed HTML tables. Constrain
			// the table itself, leaving narrow columns and buttons intact.
			if n.Data == "table" && k == "width" && !strings.HasSuffix(v, "%") {
				v = "min(" + v + ",100%)"
			}
			css.WriteString(k + ":" + v + ";")
		}
	}
	for _, a := range n.Attr {
		if a.Namespace != "" || len(a.Val) > 8192 {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(a.Val))
		switch a.Key {
		case "hidden":
			return "", false
		case "style":
			for _, d := range strings.Split(v, ";") {
				k, val, ok := strings.Cut(d, ":")
				if !ok {
					continue
				}
				k = strings.TrimSpace(k)
				val = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(val), "!important"))
				if k == "display" && val == "none" || k == "visibility" && val == "hidden" || k == "mso-hide" && val == "all" {
					return "", false
				}
				if k == "background" {
					k = "background-color"
				}
				add(k, val)
			}
		case "bgcolor":
			add("background-color", v)
		case "color", "width":
			add(a.Key, v)
		case "dir":
			if v == "rtl" || v == "ltr" || v == "auto" {
				attrs.WriteString(" dir=\"" + v + "\"")
			}
		case "align":
			if n.Data == "table" {
				if (v == "right" || v == "left") && adjacentLetterTable(n) {
					add("float", v)
				} else if v == "center" {
					add("margin-left", "auto")
					add("margin-right", "auto")
				} else if v == "right" {
					add("margin-left", "auto")
				}
				continue
			}
			// HTML align на ячейке выравнивает и вложенные таблицы.
			// Один text-align этого поведения в WebKit не сохраняет.
			if (n.Data == "td" || n.Data == "th" || n.Data == "div") && (v == "center" || v == "left" || v == "right") {
				attrs.WriteString(` align="` + v + `"`)
				continue
			}
			add("text-align", v)
		case "valign":
			add("vertical-align", v)
		case "face":
			add("font-family", v)
		case "href":
			if n.Data == "a" {
				if link := letterLink(a.Val); link != "" {
					attrs.WriteString(` href="` + link + `"`)
				}
			}
		case "rowspan", "colspan", "cellpadding", "cellspacing", "border":
			if x, err := strconv.Atoi(v); err == nil && x >= 0 && x <= 64 {
				attrs.WriteString(" " + a.Key + `="` + strconv.Itoa(x) + `"`)
			}
		case "role":
			if n.Data == "table" && (v == "presentation" || v == "none") {
				attrs.WriteString(` role="presentation"`)
			}
		}
	}
	if css.Len() > 0 {
		attrs.WriteString(` style="` + html.EscapeString(css.String()) + `"`)
	}
	return attrs.String(), true
}

// A layout row has two or three sizeable cells in a presentation table
// or a standalone block. Never stack rows of a data grid or merged cells.
func newsletterColumns(row *xhtml.Node) bool {
	if row == nil || row.Data != "tr" || row.Parent == nil {
		return false
	}
	table := row.Parent
	if table.Data == "tbody" {
		table = table.Parent
	}
	if table == nil || table.Data != "table" {
		return false
	}
	presentation := false
	for _, a := range table.Attr {
		if a.Key == "role" && (a.Val == "presentation" || a.Val == "none") {
			presentation = true
		}
	}
	if !presentation {
		for _, node := range []*xhtml.Node{row.PrevSibling, row.NextSibling} {
			if node != nil && node.Type == xhtml.TextNode {
				if node == row.PrevSibling {
					node = node.PrevSibling
				} else {
					node = node.NextSibling
				}
			}
			if node != nil {
				return false
			}
		}
	}
	cells, wide := 0, 0
	for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
		if cell.Type != xhtml.ElementNode {
			continue
		}
		cells++
		if cells > 3 || cell.Data != "td" {
			return false
		}
		width := ""
		for _, a := range cell.Attr {
			switch a.Key {
			case "colspan", "rowspan":
				return false
			case "width":
				width = a.Val
			case "style":
				for _, decl := range strings.Split(a.Val, ";") {
					if k, v, ok := strings.Cut(decl, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "width") {
						width = v
					}
				}
			}
		}
		width = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(width), "!important"))
		threshold := 150.
		if strings.HasSuffix(width, "%") {
			threshold = 25
		}
		if x, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(width, "%"), "px"), "pt"), 64); err == nil && x >= threshold {
			wide++
		}
	}
	return cells >= 2 && (wide >= 2 || presentation && wide >= 1)
}
