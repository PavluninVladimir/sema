package mail

import (
	"bytes"
	"encoding/base64"
	"github.com/PavluninVladimir/sema/server/internal/netguard"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	xhtml "golang.org/x/net/html"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/url"
	"strings"
)

type DeskPart struct {
	ID, Name, Type, CID, Location string
	Size                          int64
	Inline                        bool
}

func ContentID(raw string) string {
	id := strings.Trim(strings.TrimSpace(raw), "<>")
	if s, err := url.PathUnescape(id); err == nil {
		id = s
	}
	return strings.ToLower(strings.Trim(id, "<>"))
}

// Choose one source for both the offer and the rendered image. Some
// newsletters put a transparent placeholder in src and the photo in data-src.
func pictureSource(attrs []xhtml.Attribute) string {
	var src, lazy, srcset, blocked string
	for _, a := range attrs {
		if a.Namespace != "" {
			continue
		}
		v := strings.TrimSpace(a.Val)
		switch a.Key {
		case "hidden":
			return ""
		case "height", "width":
			size := strings.TrimSuffix(strings.ToLower(v), "px")
			if size == "0" || size == "1" {
				return ""
			}
		case "style":
			for _, rule := range strings.Split(strings.ToLower(v), ";") {
				k, val, _ := strings.Cut(rule, ":")
				k = strings.TrimSpace(k)
				val = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(val), "!important"))
				if k == "display" && val == "none" || k == "visibility" && val == "hidden" || k == "mso-hide" && val == "all" || (k == "width" || k == "height") && (val == "1px" || val == "0px" || val == "0") {
					return ""
				}
			}
		case "data-blocked-src":
			blocked = v
		case "data-src", "data-lazy-src", "data-original":
			if lazy == "" {
				lazy = v
			}
		case "src":
			src = v
		case "srcset", "data-srcset":
			if first, _, _ := strings.Cut(v, ","); srcset == "" && !strings.HasPrefix(first, "data:") {
				if fields := strings.Fields(first); len(fields) > 0 {
					srcset = fields[0]
				}
			}
		}
	}
	if len(src) >= 4 && strings.EqualFold(src[:4], "cid:") {
		return src
	}
	if lazy != "" && (src == "" || strings.HasPrefix(src, "data:") || strings.HasPrefix(src, "about:")) {
		return lazy
	}
	if blocked != "" {
		return blocked
	}
	if src == "" {
		return srcset
	}
	return src
}

func pictureSources(raw string) []string {
	if len(raw) > 1<<20 {
		return nil
	}
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	var out []string
	for len(out) < 32 {
		t := z.Next()
		if t == xhtml.ErrorToken {
			break
		}
		if t != xhtml.StartTagToken && t != xhtml.SelfClosingTagToken {
			continue
		}
		if n, _ := z.TagName(); string(n) == "img" || string(n) == "td" || string(n) == "th" || string(n) == "div" {
			tag := string(n)
			var attrs []xhtml.Attribute
			for {
				k, v, more := z.TagAttr()
				if len(k) > 0 {
					attrs = append(attrs, xhtml.Attribute{Key: string(k), Val: string(v)})
				}
				if !more {
					break
				}
			}
			src := letterBackdrop(tag, attrs)
			if tag == "img" {
				src = pictureSource(attrs)
			}
			if src != "" {
				out = append(out, src)
			}
		}
	}
	return out
}

func ReferencedImages(raw string) map[string]bool {
	ids := map[string]bool{}
	for _, src := range pictureSources(raw) {
		if len(src) > 4 && strings.EqualFold(src[:4], "cid:") {
			if id := ContentID(src[4:]); id != "" {
				ids[id] = true
			}
		}
	}
	return ids
}

// Count occurrences, including repeated logos. Each copy occupies space in
// the sanitised HTML. Reserve the same share for CID and remote pictures,
// regardless of which request completes first.
func PictureLimit(raw string) int {
	return (1500 << 10) / max(1, len(pictureSources(raw)))
}

func InlinePicture(raw []byte) string { return InlinePictureFit(raw, 1500<<10) }

// Only re-encoded pixels go to WebKit. Bound dimensions before decoding and
// resample large pictures rather than letting one photo evict all later ones.
func InlinePictureFit(raw []byte, limit int) string {
	uri, _ := PrepareDeskPicture(raw, limit)
	return uri
}

const (
	PictureTooLarge = "Файл больше 2 МиБ"
	PictureInvalid  = "Файл повреждён или формат не поддерживается"
	PictureNoSpace  = "Не хватило места для картинок в письме (1500 КиБ)"
)

// Возвращаем только фиксированное описание причины, без данных отправителя.
func PrepareDeskPicture(raw []byte, limit int) (string, string) {
	if len(raw) > MaxPictureBytes {
		return "", PictureTooLarge
	}
	if limit < 128 {
		return "", PictureNoSpace
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", PictureInvalid
	}
	if cfg.Width <= 1 || cfg.Height <= 1 {
		return "", "Скрыт пиксель отслеживания"
	}
	if cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 6000000 {
		return "", "Изображение больше 4096 пикселей по стороне или 6 Мп"
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", PictureInvalid
	}
	var out bytes.Buffer
	fits := func() bool { return out.Len() <= 768<<10 && 23+base64.StdEncoding.EncodedLen(out.Len()) <= limit }
	w, h := cfg.Width, cfg.Height
	for {
		if w*h <= 1500000 && (format != "jpeg" || w*h < 16384) {
			out.Reset()
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			if enc.Encode(&out, decoded) == nil && fits() {
				return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), ""
			}
		}
		opaque, ok := decoded.(interface{ Opaque() bool })
		if !ok || opaque.Opaque() {
			out.Reset()
			if jpeg.Encode(&out, decoded, &jpeg.Options{Quality: 82}) == nil && fits() {
				return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), ""
			}
		}
		if w <= 2 || h <= 2 {
			return "", PictureNoSpace
		}
		w, h = w*2/3, h*2/3
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), decoded, decoded.Bounds(), draw.Src, nil)
		decoded = dst
	}
}

const MaxPictureBytes = 2 << 20
const PictureBudget = 5 << 20

// Archive copies mark previously blocked sources with data-blocked-src.
// Only collect img elements. Never pass the original URL to the renderer.
func ExternalPictures(raw string) []string {
	var urls []string
	seen := map[string]bool{}
	for _, src := range pictureSources(raw) {
		if addr := externalPicture(src); addr != "" && !seen[addr] {
			seen[addr] = true
			urls = append(urls, addr)
			if len(urls) == 24 {
				break
			}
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

func displayImage(src string, pictures map[string]string, limit int) string {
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
		case "data:image/png;base64", "data:image/jpg;base64", "data:image/jpeg;base64", "data:image/gif;base64", "data:image/webp;base64":
			raw, err := base64.StdEncoding.DecodeString(data)
			if err == nil {
				return InlinePictureFit(raw, limit)
			}
		}
		return ""
	}
	if addr := externalPicture(src); addr != "" {
		return pictures["remote:"+addr]
	}
	return ""
}
