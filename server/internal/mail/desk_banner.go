package mail

import (
	"fmt"
	xhtml "golang.org/x/net/html"
	"regexp"
	"strconv"
	"strings"
)

// A source is either resolved to a local attachment, or goes through the
// existing opt-in remote image flow. Never emit a sender-controlled CSS URL.
var localBackground = regexp.MustCompile(`(?i)^url\(\s*["']?(cid:[^"'()\s]+)["']?\s*\)$`)

func letterBackdrop(tag string, attrs []xhtml.Attribute) string {
	switch tag {
	case "td", "th", "div":
	default:
		return ""
	}
	for _, a := range attrs {
		if a.Namespace != "" || len(a.Val) > 8192 {
			continue
		}
		if a.Key == "background" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Val)), "cid:") {
			return strings.TrimSpace(a.Val)
		}
		if a.Key != "style" {
			continue
		}
		for _, rule := range strings.Split(a.Val, ";") {
			k, v, _ := strings.Cut(rule, ":")
			k = strings.ToLower(strings.TrimSpace(k))
			if k != "background" && k != "background-image" {
				continue
			}
			if m := localBackground.FindStringSubmatch(strings.TrimSpace(v)); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// Word and Exchange sometimes keep the image dimensions only as CSS points.
func pictureBox(attrs []xhtml.Attribute) (int, int) {
	var w, h int
	apply := func(k, v string) {
		if k != "width" && k != "height" {
			return
		}
		v = letterLength(strings.TrimSpace(v), 4096)
		scale := 1.
		if strings.HasSuffix(v, "pt") {
			scale = 4. / 3.
		} else if !strings.HasSuffix(v, "px") {
			return
		}
		n, err := strconv.ParseFloat(v[:len(v)-2], 64)
		if err != nil || n*scale < 2 {
			return
		}
		if k == "width" {
			w = int(n*scale + .5)
		} else {
			h = int(n*scale + .5)
		}
	}
	for _, a := range attrs {
		if a.Namespace != "" || len(a.Val) > 8192 {
			continue
		}
		v := strings.ToLower(a.Val)
		if a.Key == "style" {
			for _, prop := range strings.Split(v, ";") {
				k, val, _ := strings.Cut(prop, ":")
				apply(strings.TrimSpace(k), strings.TrimSuffix(strings.TrimSpace(val), "!important"))
			}
		} else {
			apply(a.Key, v)
		}
	}
	return w, h
}

func pendingPicture(src string, attrs []xhtml.Attribute) string {
	if !strings.HasPrefix(strings.ToLower(src), "cid:") {
		return ""
	}
	w, h := pictureBox(attrs)
	if w == 0 || h == 0 {
		return ""
	}
	// A replaced element participates in table min-content sizing like the
	// final image. A fixed-width inline-block would widen narrow newsletters.
	return fmt.Sprintf(`<img aria-hidden="true" src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==" style="visibility:hidden;width:%dpx;max-width:100%%;aspect-ratio:%d/%d">`, w, w, h)
}

func DisplayPendingPictures(raw string, pictures map[string]string) (string, bool) {
	ready := true
	html := displayLetter(raw, pictures, true, &ready)
	return html, ready
}

// Some EWS gateways omit Content-ID on an inline file. Bind only an explicit
// cid:filename reference with one exact image match, never a basename URL.
func bindInlineNames(raw string, parts []DeskPart) {
	refs := ReferencedImages(raw)
	if len(refs) == 0 {
		return
	}
	byName := map[string]int{}
	for i, p := range parts {
		if p.CID != "" {
			delete(refs, p.CID)
			continue
		}
		if !p.Inline || !strings.HasPrefix(strings.ToLower(p.Type), "image/") {
			continue
		}
		key := ContentID(p.Name)
		if key == "" || strings.ContainsAny(key, "/\\") {
			continue
		}
		if _, ok := byName[key]; ok {
			byName[key] = -1
		} else {
			byName[key] = i
		}
	}
	for cid := range refs {
		if i, ok := byName[cid]; ok && i >= 0 {
			parts[i].CID = cid
		}
	}
}
