package mail

import (
	"net/textproto"
	"strings"
	"testing"
)

const deskPNG = "iVBORw0KGgoAAAANSUhEUgAAABQAAAAUCAIAAAAC64paAAAAIUlEQVR4nGKRC9jHQC5gIlvnqOZRzaOaRzVTRTMgAAD//wVyAVfARCA1AAAAAElFTkSuQmCC"

func TestDeskLetterLocation(t *testing.T) {
	for _, tc := range []struct{ name, base, prefix, src, location, cid string }{
		{"absolute", "", "", "https://EXAMPLE.org/p/a.png#x", "https://example.org/p/a.png", ""},
		{"relative", "", "", "./a.png", "a.png", ""},
		{"html-base", "", `<base href="https://example.org/p/">`, "a.png", "https://example.org/p/a.png", ""},
		{"mime-base", "https://example.org/news/item.htm", "", "../a.png", "https://example.org/a.png", ""},
		{"both", "", "", "https://example.org/a.png", "https://example.org/a.png", "logo@local"},
		{"escaped", "", "", "a.png?a=1&amp;b=2", "a.png?a=1&b=2", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.prefix + `<p>Text</p><IMG class="cover" src="` + tc.src + `" alt="Logo"><img data-blocked-src="` + tc.src + `"/><img src="https://other.example.org/a.png">`
			parts := []DeskPart{{Type: "image/png", Location: tc.location, CID: tc.cid}}
			bound := BindLetterImages(raw, tc.base, parts)
			id := parts[0].CID
			if id == "" || (tc.cid != "" && tc.cid != id) || !ReferencedImages(bound)[id] {
				t.Fatal(bound, id)
			}
			if urls := ExternalPictures(bound); len(urls) != 1 || urls[0] != "https://other.example.org/a.png" {
				t.Fatal(bound, urls)
			}
			got := DisplayPictures(bound, map[string]string{id: "data:image/png;base64,AAAA"})
			if strings.Count(got, "<img") != 2 || strings.Contains(got, "https:") {
				t.Fatal(got)
			}
		})
	}
}
func TestDeskLocationNoGuessing(t *testing.T) {
	const raw = `<img src="https://one.example.org/a.png">`
	for _, parts := range [][]DeskPart{
		{{Location: "https://two.example.org/a.png"}}, {{Name: "a.png"}}, {{Location: "https://one.example.org/A.png"}}, {{Location: "https://one.example.org/a.png?id=123"}},
		{{Location: "https://one.example.org/a.png"}, {Location: "https://one.example.org/a.png"}},
		{{Location: "https://one.example.org/a.png", Type: "text/plain"}},
	} {
		if got := BindLetterImages(raw, "", parts); got != raw {
			t.Fatal(got)
		}
	}
	const refs = `<img src="cid:desk-location-1@local.invalid"><img src="a.png">`
	parts := []DeskPart{{Location: "a.png"}}
	if got := BindLetterImages(refs, "", parts); len(ReferencedImages(got)) != 2 {
		t.Fatal(got)
	}
}
func TestDeskSignedLocationScope(t *testing.T) {
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "multipart/mixed; boundary=outer")
	const img = "Content-Type: image/png\r\nContent-Location: logo.png\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	const raw = "--outer\r\nContent-Type: multipart/related; boundary=one\r\n\r\n--one\r\n" + img + deskPNG + "\r\n--one\r\nContent-Type: text/html\r\n\r\n<img src=\"logo.png\">\r\n--one--\r\n" +
		"--outer\r\nContent-Type: multipart/related; boundary=two\r\n\r\n--two\r\n" + img + "YWJj\r\n--two--\r\n--outer--\r\n"
	r := signedReader{images: map[string][]byte{}}
	if err := r.read(h, strings.NewReader(raw), 0); err != nil {
		t.Fatal(err)
	}
	pics := map[string]string{}
	for k, b := range r.images {
		pics[k] = InlinePicture(b)
	}
	if len(pics) != 1 || !strings.Contains(DisplayPictures(r.body.HTML, pics), "<img") || len(ExternalPictures(r.body.HTML)) != 0 {
		t.Fatal(r.body.HTML, len(pics))
	}
}
