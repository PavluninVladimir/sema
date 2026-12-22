package mail

import (
	"bytes"
	"encoding/base64"
	xhtml "golang.org/x/net/html"
	"html"
	"io"
	"mime/quotedprintable"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DisplayText only repairs a transport encoding for display. It never writes
// to the archive. A clipped preview may start inside a base64 quartet.
func DisplayText(raw string) string {
	text := strings.TrimSpace(raw)
	if len(text) < 24 || len(text) > 2<<20 {
		return raw
	}
	if strings.Count(text, "=") >= 6 && (strings.Contains(strings.ToUpper(text), "=D0=") || strings.Contains(strings.ToUpper(text), "=D1=")) {
		b, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(text)))
		if err == nil && utf8.Valid(b) && readable(string(b)) {
			return string(b)
		}
	}
	head, tail := leadingB64(text)
	if len(head) < 32 {
		return raw
	}
	compact := strings.Join(strings.Fields(head), "")
	if len(compact) < 32 || len(compact)*4 < len(head)*3 {
		return raw
	}
	compact = strings.TrimRight(compact, "=")
	for offset := 0; offset < 4; offset++ {
		v := compact[offset:]
		if len(v)%4 == 1 {
			v = v[:len(v)-1]
		}
		dec, err := base64.RawStdEncoding.DecodeString(v)
		if err != nil || len(dec) < 12 {
			continue
		}
		// Only discard fragments of a UTF-8 character at a known cut.
		for offset > 0 && len(dec) > 0 && !utf8.RuneStart(dec[0]) {
			dec = dec[1:]
		}
		for n := 0; n < 3 && len(dec) > 0; n++ {
			ch, w := utf8.DecodeLastRune(dec)
			if ch != utf8.RuneError || w != 1 {
				break
			}
			dec = dec[:len(dec)-1]
		}
		if !utf8.Valid(dec) {
			continue
		}
		out := string(dec)
		if !readable(out) {
			continue
		}
		if offset > 0 {
			out = "…" + out
		}
		if tail != "" {
			out += " " + tail
		}
		return out
	}
	return raw
}

func readable(s string) bool {
	letters, spaces := 0, 0
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			spaces++
		case unicode.IsControl(r) || r == utf8.RuneError:
			return false
		case unicode.IsLetter(r):
			letters++
		}
	}
	return letters >= 6 && spaces > 0
}

// Reconstruct the document from text and a small set of structural tags.
// Plain structural consumers receive no presentation attributes.
func DisplayHTML(raw string) string { return displayLetter(raw, nil, false, nil) }
func DisplayPictures(raw string, pictures map[string]string) string {
	return displayLetter(raw, pictures, true, nil)
}
func displayLetter(raw string, pictures map[string]string, formatted bool, ready *bool) string {
	if strings.TrimSpace(raw) == "" || len(raw) > 1<<20 {
		return ""
	}
	root, err := xhtml.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	var sheet letterSheet
	if formatted {
		sheet.collect(root)
		if sheet.rules.Len() > 0 {
			out.WriteString("<style>" + sheet.rules.String() + "</style>")
		}
	}
	count, visible := 0, 0
	imageCount := 0
	limit := 0
	var write func(*xhtml.Node, int, bool) bool
	write = func(n *xhtml.Node, depth int, inColumns bool) bool {
		columns := false
		count++
		if depth > 80 || count > 16000 || out.Len() > 2<<20 {
			return false
		}
		tag := ""
		before, seen, images := out.Len(), visible, imageCount
		var backdrop string
		switch n.Type {
		case xhtml.TextNode:
			out.WriteString(html.EscapeString(n.Data))
			if strings.Trim(n.Data, " \r\n\t\u00a0\u200b\u200c\u200d\u2060\ufeff") != "" {
				visible++
			}
		case xhtml.ElementNode:
			if n.Namespace != "" {
				return true
			}
			var attrs string
			if formatted {
				var show bool
				attrs, show = letterAttrs(n)
				attrs += sheet.attribute(n)
				if src := letterBackdrop(n.Data, n.Attr); src != "" && imageCount < 32 {
					imageCount++
					if uri := displayImage(src, pictures, limit); strings.HasPrefix(uri, "data:image/png;base64,") || strings.HasPrefix(uri, "data:image/jpeg;base64,") {
						if out.Len()+len(uri) < 1800<<10 {
							backdrop = `<img style="display:block;max-width:100%;" src="` + html.EscapeString(uri) + `">`
							// Keep text legible when the sender placed it over a photo.
							// Only image-only containers can turn into an inline banner.
							for child := n.FirstChild; child != nil; child = child.NextSibling {
								if (child.Type == xhtml.ElementNode && child.Data != "br") || (child.Type == xhtml.TextNode && strings.TrimSpace(child.Data) != "") {
									backdrop = ""
									break
								}
							}
						}
					} else if ready != nil {
						*ready = false
					}
				}
				columns = n.Data == "tr" && newsletterColumns(n)
				if columns {
					attrs += ` data-desk-columns=""`
				}
				if !show {
					return true
				}
			}
			switch n.Data {
			case "head", "script", "style", "iframe", "embed", "svg", "object", "canvas", "template", "noscript", "select", "button", "audio", "video", "textarea", "form":
				return true
			case "img":
				if src := pictureSource(n.Attr); formatted && src != "" && imageCount < 32 {
					imageCount++
					if limit == 0 && len(src) >= 5 && strings.EqualFold(src[:5], "data:") {
						limit = PictureLimit(raw)
					}
					if picture := displayImage(src, pictures, limit); (strings.HasPrefix(picture, "data:image/png;base64,") || strings.HasPrefix(picture, "data:image/jpeg;base64,")) && out.Len()+len(picture) < 1800<<10 {
						out.WriteString(`<img src="` + html.EscapeString(picture) + `"` + attrs + `>`)
						visible++
						return true
					}
					if ready != nil && strings.HasPrefix(strings.ToLower(src), "cid:") {
						if placeholder := pendingPicture(src, n.Attr); placeholder != "" {
							visible++
							out.WriteString(placeholder)
							return true
						}
						*ready = false
					}
				}
				for _, a := range n.Attr {
					if a.Namespace == "" && a.Key == "alt" && strings.TrimSpace(a.Val) != "" {
						alt := html.EscapeString(a.Val)
						// Обычный текст с overflow-wrap:anywhere превращал подпись
						// маленькой иконки в столбец высотой со всё письмо.
						if formatted {
							out.WriteString(`<span data-desk-alt="" role="img" aria-label="` + alt + `" title="` + alt + `">` + alt + `</span>`)
						} else {
							out.WriteString(alt)
						}
						visible++
						break
					}
				}
				return true
			case "br", "hr":
				out.WriteString("<" + n.Data + ">")
				return true
			case "b", "strong", "em", "i", "u", "s", "del", "pre", "code", "p", "ol", "ul", "li", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "table", "thead", "tbody", "tr", "th", "td", "div", "span", "a", "small", "sup", "sub", "address", "article", "section", "header", "footer", "caption", "tfoot", "center", "figure", "figcaption", "dl", "dt", "dd":
				tag = n.Data
				if !formatted && (tag == "a" || tag == "span") {
					tag = ""
				}
			case "font":
				if formatted {
					tag = "span"
				}
			}
			if tag != "" {
				out.WriteString("<" + tag + attrs + ">")
				if backdrop != "" {
					out.WriteString(backdrop)
					visible++
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if !write(ch, depth+1, columns) {
				return false
			}
		}
		// Decorative image-only cells must not keep an empty column
		// when an external image is unavailable. Rebuilt on explicit load.
		if formatted && tag == "td" && (images < imageCount || inColumns) && seen == visible && n.Parent != nil && n.Parent.Data == "tr" {
			out.Truncate(before)
			return true
		}
		if tag != "" {
			out.WriteString("</" + tag + ">")
		}
		return true
	}
	if !write(root, 0, false) || visible == 0 || out.Len() > 2<<20 {
		return ""
	}
	return out.String()
}
