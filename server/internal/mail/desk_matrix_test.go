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
