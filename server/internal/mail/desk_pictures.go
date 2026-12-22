package mail

import (
	"bytes"
	"encoding/base64"
	"github.com/PavluninVladimir/sema/server/internal/netguard"
	xhtml "golang.org/x/net/html"
	"image"
	_ "image/gif"
	"image/jpeg"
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
	if len(raw) > MaxPictureBytes {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 1 || cfg.Height <= 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 6000000 {
		return ""
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	if cfg.Width*cfg.Height <= 1500000 {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if enc.Encode(&out, decoded) == nil && out.Len() <= 768<<10 {
			return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
		}
		out.Reset()
	}
	if jpeg.Encode(&out, decoded, &jpeg.Options{Quality: 82}) != nil || out.Len() > 768<<10 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}

const MaxPictureBytes = 2 << 20
const PictureBudget = 5 << 20

// Archive copies mark previously blocked sources with data-blocked-src.
// Only collect img elements. Never pass the original URL to the renderer.
func ExternalPictures(raw string) []string {
	var urls []string
	if len(raw) > 1<<20 {
		return nil
	}
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	seen := map[string]bool{}
	for len(urls) < 24 {
		t := z.Next()
		if t == xhtml.ErrorToken {
			break
		}
		if t != xhtml.StartTagToken && t != xhtml.SelfClosingTagToken {
			continue
		}
		name, more := z.TagName()
		if string(name) != "img" {
			continue
		}
		src := ""
		hidden := false
		for more {
			k, v, next := z.TagAttr()
			more = next
			switch string(k) {
			case "src", "data-blocked-src":
				src = string(v)
			case "height", "width":
				n := strings.TrimSuffix(strings.TrimSpace(string(v)), "px")
				if n == "1" || n == "0" {
					hidden = true
				}
			case "hidden":
				hidden = true
			}
		}
		if addr := externalPicture(src); !hidden && addr != "" && !seen[addr] {
			seen[addr] = true
			urls = append(urls, addr)
		}
	}
	return urls
}
func externalPicture(src string) string {
	src = strings.TrimSpace(src)
	if len(src) > 4096 {
		return ""
	}
	if strings.HasPrefix(src, "//") {
		src = "https:" + src
	}
	u, err := url.Parse(src)
	if err != nil || netguard.ValidateURL(u) != nil || (u.Port() != "" && !(u.Scheme == "https" && u.Port() == "443") && !(u.Scheme == "http" && u.Port() == "80")) {
		return ""
	}
	u.Fragment = ""
	return u.String()
}

func displayImage(src string, pictures map[string]string) string {
	src = strings.TrimSpace(src)
	if len(src) < 5 {
		return ""
	}
	if strings.EqualFold(src[:4], "cid:") {
		return pictures[ContentID(src[4:])]
	}
	if strings.EqualFold(src[:5], "data:") {
		head, data, ok := strings.Cut(src, ",")
		if !ok {
			return ""
		}
		switch strings.ToLower(head) {
		case "data:image/png;base64", "data:image/jpg;base64", "data:image/jpeg;base64", "data:image/gif;base64":
			raw, err := base64.StdEncoding.DecodeString(data)
			if err == nil {
				return InlinePicture(raw)
			}
		}
		return ""
	}
	if addr := externalPicture(src); addr != "" {
		return pictures["remote:"+addr]
	}
	return ""
}
