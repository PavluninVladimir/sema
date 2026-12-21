package mail

import (
	"bytes"
	"encoding/base64"
	xhtml "golang.org/x/net/html"
	"image"
	_ "image/gif"
	"image/png"
	"net/url"
	"strings"
)

type DeskPart struct {
	ID, Name, Type, CID string
	Size                int64
	Inline              bool
}

func ContentID(raw string) string {
	id := strings.Trim(strings.TrimSpace(raw), "<>")
	if s, err := url.PathUnescape(id); err == nil {
		id = s
	}
	return strings.ToLower(strings.Trim(id, "<>"))
}
func ReferencedImages(raw string) map[string]bool {
	ids := map[string]bool{}
	if len(raw) > 1<<20 {
		return ids
	}
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	for {
		t := z.Next()
		if t == xhtml.ErrorToken {
			return ids
		}
		if t != xhtml.StartTagToken && t != xhtml.SelfClosingTagToken {
			continue
		}
		name, more := z.TagName()
		if !strings.EqualFold(string(name), "img") {
			continue
		}
		for more {
			key, val, again := z.TagAttr()
			more = again
			if strings.EqualFold(string(key), "src") && len(val) > 4 && strings.EqualFold(string(val[:4]), "cid:") {
				if id := ContentID(string(val[4:])); id != "" {
					ids[id] = true
				}
			}
		}
	}
}

// Decode locally and re-encode as PNG. Sender-provided URLs, SVG, metadata,
// tracking pixels and animated frames never reach the native renderer.
func InlinePicture(raw []byte) string {
	if len(raw) > 512<<10 {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 1 || cfg.Height <= 1 || cfg.Width > 2048 || cfg.Height > 2048 || cfg.Width*cfg.Height > 1500000 {
		return ""
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	if png.Encode(&out, decoded) != nil || out.Len() > 768<<10 {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}
