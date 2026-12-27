package mail

import (
	"net/textproto"
	"strings"
	"testing"
)

func TestDeskLetterFormats(t *testing.T) {
	for _, test := range []struct{ name, kind, encoding, raw, want string }{
		{"plain", "text/plain; charset=UTF-8", "8bit", "План\r\nСрок", "План"},
		{"legacy", "text/plain; charset=windows-1251", "base64", "z/Do4uXy", "Привет"},
		{"HTML", "text/html", "quoted-printable", "<b>caf=C3=A9</b>", "<b>café</b>"},
		{"mixed", "multipart/mixed; boundary=a", "", "--a\r\nContent-Type: text/html\r\nContent-Disposition: attachment\r\n\r\nwrong\r\n--a\r\nContent-Type: text/plain\r\n\r\nBody\r\n--a--\r\n", "Body"},
		{"alternative", "multipart/alternative; boundary=a", "", "--a\r\nContent-Type: text/plain\r\n\r\ntext\r\n--a\r\nContent-Type: text/html\r\n\r\n<strong>HTML</strong>\r\n--a--\r\n", "<strong>HTML</strong>"},
		{"invitation", "multipart/alternative; boundary=a", "", "--a\r\nContent-Type: text/plain\r\n\r\nMeeting\r\n--a\r\nContent-Type: text/calendar\r\n\r\nBEGIN:VCALENDAR\r\n--a--\r\n", "Meeting"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := textproto.MIMEHeader{}
			h.Set("Content-Type", test.kind)
			h.Set("Content-Transfer-Encoding", test.encoding)
			r := signedReader{images: map[string][]byte{}}
			if err := r.read(h, strings.NewReader(test.raw), 0); err != nil {
				t.Fatal(err)
			}
			out := DisplayPictures(r.body.HTML, nil)
			if out == "" {
				out = r.body.Text
			}
			if !strings.Contains(out, test.want) || strings.Contains(out, "wrong") {
				t.Fatal(out)
			}
		})
	}
}
func TestDeskLetterBlockedImageColumn(t *testing.T) {
	in := `<table align="center" width="640"><tr><td width="360"><a href="https://example.org"><img src="https://img.invalid/cover.png"></a></td><td>Событие</td></tr></table>`
	out := DisplayPictures(in, nil)
	if strings.Count(out, "<td") != 1 || strings.Contains(out, "text-align:center") || !strings.Contains(out, "Событие") {
		t.Fatal(out)
	}
	out = DisplayPictures(in, map[string]string{"remote:https://img.invalid/cover.png": "data:image/png;base64,AAAA"})
	if strings.Count(out, "<td") != 2 || !strings.Contains(out, "<img") {
		t.Fatal(out)
	}
}

func TestDeskLetterNarrowDigest(t *testing.T) {
	const digest = `<table role="presentation" width="640" align="center"><tr><td width="50%">&#8203;<table width="310"><tr><td><img width="310" src="https://img.example/cover.webp"></td></tr></table></td><td width="50%"><table width="310" align="center"><tr><td align="center"><h2>Клиентоориентированность</h2><p>Общая встреча сотрудников. Обсудим итоги года и планы на следующий квартал.</p></td></tr></table></td></tr></table>`
	for _, loaded := range []bool{false, true} {
		pictures := map[string]string{}
		if loaded {
			pictures["remote:https://img.example/cover.webp"] = "data:image/png;base64,AAAA"
		}
		html := DisplayPictures(digest, pictures)
		if !strings.Contains(html, "data-desk-columns") || !strings.Contains(html, "Клиентоориентированность") || strings.Contains(html, "https://") ||
			strings.Contains(html, "<img") != loaded || (!loaded && strings.Count(html, "<td") != 2) {
			t.Fatal(html)
		}
	}
	for _, raw := range []string{
		`<table><tr><th>Отдел</th><th>Срок</th></tr><tr><td width="50%">ИТ</td><td width="50%">Пт</td></tr></table>`,
		`<table><tr><td colspan="2" width="50%">Отдел</td><td width="50%">Срок</td></tr></table>`,
	} {
		if html := DisplayPictures(raw, nil); strings.Contains(html, "data-desk-columns") {
			t.Fatal(html)
		}
	}
}
func TestDeskPictureSourcesAgree(t *testing.T) {
	raw := `<img src="data:image/gif;base64,AAAA" data-src="https://img.example/a"><img srcset="//img.example/b 1x, //img.example/b2 2x"><img style="display:none" src="https://img.example/pixel"><img src="https://img.example/b"><img src="cid:test"><img data-original="http://127.0.0.1/x">`
	urls := ExternalPictures(raw)
	if len(urls) != 2 || urls[0] != "https://img.example/a" || urls[1] != "https://img.example/b" || !ReferencedImages(raw)["test"] {
		t.Fatal(urls)
	}
	const uri = "data:image/png;base64,AAAA"
	if html := DisplayPictures(raw, map[string]string{"remote:" + urls[0]: uri, "remote:" + urls[1]: uri, "test": uri}); strings.Count(html, "<img") != 4 || strings.Contains(html, "http") {
		t.Fatal(html)
	}
}
