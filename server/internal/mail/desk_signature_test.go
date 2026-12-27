package mail

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestDeskSignatureInline(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 12, 8))); err != nil {
		t.Fatal(err)
	}
	sig := Signature{Name: "Рабочая", Text: "Имя <а>", Format: `{"runs":[{"start":0,"end":6,"mask":1}]}`, Logo: base64.StdEncoding.EncodeToString(buf.Bytes())}
	raw, _ := json.Marshal(sig)
	m := Message{From: "a@example.org", To: []string{"b@example.org"}, Text: "Привет\n\n" + sig.Text + "\n\n> Цитата", Subject: "Подпись"}
	if err := m.ApplySignature(string(raw), `{"runs":[{"start":0,"end":12,"mask":2}]}`); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"<em>Привет</em>", "<strong>Имя</strong> &lt;а&gt;", "cid:signature@sema.local", "&gt; Цитата"} {
		if !strings.Contains(m.HTML, part) {
			t.Fatalf("missing %s in %s", part, m.HTML)
		}
	}
	if strings.Index(m.HTML, "cid:") > strings.Index(m.HTML, "Цитата") {
		t.Fatal("logo after quote")
	}
	data, err := Build(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"multipart/related", "multipart/alternative", "image/png", "<signature@sema.local>", "Content-Disposition: inline", "text/plain", "text/html"} {
		if !bytes.Contains(data, []byte(p)) {
			t.Fatalf("missing %s", p)
		}
	}
	m = Message{Text: "Без подписи"}
	if err := m.ApplySignature(string(raw), ""); err != nil || len(m.logo) != 0 || m.HTML != "" {
		t.Fatal("deleted signature restored")
	}
	sig.Logo = base64.StdEncoding.EncodeToString([]byte("<svg/>"))
	if sig.Validate() == nil {
		t.Fatal("unsafe logo")
	}
}
