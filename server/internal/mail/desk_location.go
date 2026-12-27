package mail

import (
	"net/url"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
)

// Content-Location is a local lookup key, never permission to fetch a URL.
// Keep paths and queries case sensitive. In particular do not match by basename.
func letterLocation(raw string, base *url.URL) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || raw[0] == '#' || strings.Contains(raw, `\`) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || (u.Scheme != "" && u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	u.Fragment, u.RawFragment = "", ""
	u.Host = strings.ToLower(u.Host)
	if u.Host == "" && u.Scheme != "" {
		return nil
	}
	if u.Host == "" && base == nil {
		u.Path = strings.TrimPrefix(u.Path, "./")
	}
	return u
}

func letterBase(raw, document string) *url.URL {
	base := letterLocation(document, nil)
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return base
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			tag, _ := z.TagName()
			switch string(tag) {
			case "body", "img":
				return base
			case "base":
				for {
					k, v, more := z.TagAttr()
					if string(k) == "href" {
						if u := letterLocation(string(v), base); u != nil {
							return u
						}
						return base
					}
					if !more {
						break
					}
				}
			}
		}
	}
}

// BindLetterImages runs on the display copy only, before extracting remote
// candidates. The original, downloadable MIME attachments are untouched.
func BindLetterImages(raw, document string, parts []DeskPart) string {
	if raw == "" || len(raw) > 1<<20 || len(parts) == 0 {
		return raw
	}
	bindInlineNames(raw, parts)
	hasLocation := false
	for _, p := range parts {
		if p.Location != "" {
			hasLocation = true
			break
		}
	}
	if !hasLocation {
		return raw
	}
	base := letterBase(raw, document)
	byURL := map[string]int{}
	ids := map[string]int{}
	for i, p := range parts {
		if p.CID != "" {
			ids[p.CID]++
		}
		t := strings.ToLower(p.Type)
		if t != "" && !strings.HasPrefix(t, "image/") && t != "application/octet-stream" {
			continue
		}
		if u := letterLocation(p.Location, base); u != nil {
			key := u.String()
			if _, exists := byURL[key]; exists {
				byURL[key] = -1
			} else {
				byURL[key] = i
			}
		}
	}
	if len(byURL) == 0 {
		return raw
	}
	referenced := ReferencedImages(raw)
	var out strings.Builder
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	last, end, seq, seen := 0, 0, 0, 0
	for seen < 32 {
		typ := z.Next()
		if typ == xhtml.ErrorToken {
			break
		}
		start := end
		end += len(z.Raw())
		if typ != xhtml.StartTagToken && typ != xhtml.SelfClosingTagToken {
			continue
		}
		name, _ := z.TagName()
		if string(name) != "img" {
			continue
		}
		token := xhtml.Token{Type: typ, Data: "img"}
		for {
			k, v, more := z.TagAttr()
			if len(k) > 0 {
				token.Attr = append(token.Attr, xhtml.Attribute{Key: string(k), Val: string(v)})
			}
			if !more {
				break
			}
		}
		src := pictureSource(token.Attr)
		if src == "" {
			continue
		}
		seen++
		u := letterLocation(src, base)
		if u == nil {
			continue
		}
		i, ok := byURL[u.String()]
		if !ok || i < 0 {
			continue
		}
		p := &parts[i]
		if p.CID == "" || ids[p.CID] > 1 || len(p.CID) > 512 || ContentID(p.CID) != p.CID {
			for {
				seq++
				id := "desk-location-" + strconv.Itoa(seq) + "@local.invalid"
				if ids[id] == 0 && !referenced[id] {
					p.CID = id
					ids[id] = 1
					break
				}
			}
		}
		attrs := token.Attr[:0]
		for _, a := range token.Attr {
			switch a.Key {
			case "src", "data-blocked-src", "data-src", "data-lazy-src", "data-original", "srcset", "data-srcset":
			default:
				attrs = append(attrs, a)
			}
		}
		token.Attr = append(attrs, xhtml.Attribute{Key: "src", Val: "cid:" + p.CID})
		out.WriteString(raw[last:start])
		out.WriteString(token.String())
		last = end
	}
	if last == 0 || out.Len()+len(raw)-last > 1<<20 {
		return raw
	}
	out.WriteString(raw[last:])
	return out.String()
}
