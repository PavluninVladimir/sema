package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestDeskReadableAndPrivate(t *testing.T) {
	msg := "Добрый день! В четверг общий созвон, повестка внутри."
	raw := base64.StdEncoding.EncodeToString([]byte(msg))
	for n := 0; n < 4; n++ {
		got := DisplayText(raw[n:40] + " \n " + raw[40:])
		if !strings.Contains(got, "день! В четверг общий созвон") {
			t.Fatalf("offset %d: %q", n, got)
		}
	}
	for _, raw := range []string{"Hello world. Please leave my content alone.", strings.Repeat("1234567890", 30), base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0, 1, 2, 3}, 44)), msg} {
		if DisplayText(raw) != raw {
			t.Error("corrupted plain or binary")
		}
	}
	if s := DisplayText("=D0=94=D0=BE=D0=B1=D1=80=D1=8B=D0=B9 =D0=B4=D0=B5=D0=BD=D1=8C"); s != "Добрый день" {
		t.Fatal(s)
	}
	safe := DisplayHTML("<style>@import 'https://x'</style><p onclick='bad()'>День <b>один</b><a href='https://x'>Подробнее</a></p><img src='https://x'><script>bad()</script><iframe src='https://x'></iframe><table><tr><td>А</td></tr></table>")
	for _, v := range []string{"https", "href", "src", "bad", "script", "onclick"} {
		if strings.Contains(safe, v) {
			t.Fatal(safe)
		}
	}
	if !strings.Contains(safe, "<b>один</b>") || !strings.Contains(safe, "<td>А</td>") || !strings.Contains(safe, "Подробнее") {
		t.Fatal(safe)
	}
}
func TestDeskStyledMIME(t *testing.T) {
	text := "Сроки <script>\nПроект\tДата\nПлан\tЧетверг"
	n := len("Сроки <script>\n")
	f := fmt.Sprintf("{\"runs\":[{\"start\":0,\"end\":10,\"mask\":3},{\"start\":%d,\"end\":%d,\"mask\":64}],\"size\":14,\"priority\":1}", n, len(text))
	rich, p, err := DraftHTML(text, f)
	if err != nil || !strings.Contains(rich, "<strong><em>Сроки</em></strong>") || !strings.Contains(rich, "<td>Четверг</td>") || strings.Contains(rich, "<script>") {
		t.Fatal(rich, err)
	}
	for _, bad := range []string{strings.Replace(f, "10,", "9,", 1), strings.Replace(f, "14,", "99,", 1), strings.Replace(f, "64}", "234}", 1)} {
		if _, _, err := DraftHTML(text, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, attach := range []bool{false, true} {
		m := Message{From: "a@example.org", To: []string{"b@example.org"}, Bcc: []string{"hidden@example.org"}, Subject: "План", Text: text, HTML: rich, Priority: p}
		if attach {
			m.Files = []OutgoingFile{{Name: "план.txt", Data: []byte("file")}}
		}
		data, err := Build(m)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Header.Get("Importance") != "high" || bytes.Contains(data, []byte("hidden@example.org")) {
			t.Fatal("headers")
		}
		typ, par, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		var r io.Reader = msg.Body
		if attach {
			if typ != "multipart/mixed" {
				t.Fatal(typ)
			}
			outer := multipart.NewReader(r, par["boundary"])
			part, err := outer.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			typ, par, _ = mime.ParseMediaType(part.Header.Get("Content-Type"))
			data, err = io.ReadAll(part)
			if err != nil {
				t.Fatal(err)
			}
			file, err := outer.NextPart()
			if err != nil || file.FileName() != "план.txt" {
				t.Fatal(err)
			}
			r = bytes.NewReader(data)
		}
		if typ != "multipart/alternative" {
			t.Fatal(typ)
		}
		parts := multipart.NewReader(r, par["boundary"])
		for i, want := range []string{text, rich} {
			part, err := parts.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			data, err = io.ReadAll(part)
			if err != nil || strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")) != want {
				t.Fatalf("part %d: %s %v", i, data, err)
			}
		}
	}
}
