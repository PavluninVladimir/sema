package mail

import (
	"strings"
	"testing"
)

func TestDeskNewsletter(t *testing.T) {
	raw := `<head><link href="//remote"><style>@import "x"</style></head>
 <table width="100%" role="presentation" cellpadding="0"><tr><td bgcolor="#eff6ff" style="padding: 20px; background-image:url(//tracker);position:fixed">
 <table><tr><td><span style="font-weight:700;color:rgb(24, 42, 123);font-size:22px">Заголовок</span></td></tr>
 <tr><td colspan=2><p>Завтра в 11:00</p><a href="https://example.org/a?x=1&amp;y=2" onclick="bad()">Подробнее</a>
 <img src='cid:test'><img src="http://tracking.invalid" alt="Фото">
 <form><input value=secret></form><svg><script>bad()</script></svg>
 <span style="display:none!important">preheader</span></td></tr></table></td></tr></table>`
	safe := DisplayPictures(raw, map[string]string{"test": "data:image/png;base64,AAAA"})
	for _, want := range []string{`role="presentation"`, "width:100%;", "background-color:#eff6ff;", "padding:20px;", "font-weight:700;", "color:rgb(24, 42, 123);", "font-size:22px;", "</span></td></tr>", "<p>Завтра в 11:00</p>", `colspan="2"`, letterLink("https://example.org/a?x=1&y=2"), "Подробнее", "data:image/png;base64,AAAA", "Фото"} {
		if want == "" || !strings.Contains(safe, want) {
			t.Fatal(want, safe)
		}
	}
	for _, bad := range []string{"url(", "tracker", "http:", "https:", "position", "onclick", "bad()", "preheader", "<form", "secret", "<script", "<link", "<svg"} {
		if strings.Contains(safe, bad) {
			t.Fatal(bad, safe)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,hi", "file:///tmp/x", "mailto:user@test", "https://user@host/", "https://a\\b/", "https://foo\u202e.com", "//example.org", "https:///bad"} {
		if letterLink(bad) != "" {
			t.Fatal(bad)
		}
	}
	if s := DisplayPictures(`<a href="javascript:x" style="color:#fff;background:uRl(x);margin:calc(10px);font-size:200px;behavior:bad;position:fixed">текст</a>`, nil); s != `<a style="color:#fff;">текст</a>` {
		t.Fatal(s)
	}
}
