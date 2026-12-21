package mail

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

type Signature struct {
	Name   string `json:"name"`
	Text   string `json:"text"`
	Format string `json:"format"`
	Logo   string `json:"logo"`
}

func (s Signature) Validate() error {
	if strings.TrimSpace(s.Name) == "" || len(s.Name) > 200 || strings.ContainsAny(s.Name, "\r\n\x00") || len(s.Text) > 16384 || strings.TrimSpace(s.Text) == "" || strings.ContainsRune(s.Text, 0) {
		return fmt.Errorf("Укажите название и текст каждой подписи. Допустимо до 16 КБ текста")
	}
	if _, _, err := DraftHTML(s.Text, s.Format); err != nil {
		return err
	}
	if s.Logo != "" {
		_, _, _, err := s.image()
		return err
	}
	return nil
}
func (s Signature) image() ([]byte, string, int, error) {
	invalid := fmt.Errorf("Выберите PNG или JPEG размером до 256 КБ и до 2048 × 1200 пикселей")
	if len(s.Logo) > base64.StdEncoding.EncodedLen(256<<10) {
		return nil, "", 0, invalid
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s.Logo)
	if err != nil || len(b) > 256<<10 {
		return nil, "", 0, invalid
	}
	c, k, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (k != "jpeg" && k != "png") || c.Width < 1 || c.Height < 1 || c.Width > 2048 || c.Height > 1200 {
		return nil, "", 0, invalid
	}
	if _, _, err := image.Decode(bytes.NewReader(b)); err != nil {
		return nil, "", 0, invalid
	}
	return b, k, min(c.Width, 220), nil
}
func ParseSignature(raw string) (Signature, error) {
	var sig Signature
	if len(raw) > 1<<20 || json.Unmarshal([]byte(raw), &sig) != nil {
		return sig, fmt.Errorf("Проверьте подпись")
	}
	return sig, sig.Validate()
}

// Preserve the typed text and the quoted message around an untouched signature.
func (m *Message) ApplySignature(raw, format string) error {
	if raw == "" {
		return nil
	}
	sig, err := ParseSignature(raw)
	if err != nil {
		return err
	}
	i := strings.Index(m.Text, "\n\n"+sig.Text)
	if i < 0 {
		return nil
	}
	i += 2
	var f draftStyle
	if _, _, err := DraftHTML(m.Text, format); err != nil {
		return err
	}
	if format != "" {
		if err := json.Unmarshal([]byte(format), &f); err != nil {
			return err
		}
	}
	span := func(begin, end int) (string, error) {
		if end <= begin {
			return "", nil
		}
		part := f
		part.Runs = nil
		for _, run := range f.Runs {
			run.Start = max(begin, run.Start) - begin
			run.End = min(end, run.End) - begin
			if run.Start < run.End {
				part.Runs = append(part.Runs, run)
			}
		}
		data, _ := json.Marshal(part)
		html, _, err := draftHTML(m.Text[begin:end], string(data), true)
		return html, err
	}
	before, err := span(0, i)
	if err != nil {
		return err
	}
	after, err := span(i+len(sig.Text), len(m.Text))
	if err != nil {
		return err
	}
	html, _, err := draftHTML(sig.Text, sig.Format, true)
	if err != nil {
		return err
	}
	if sig.Logo != "" {
		b, kind, width, err := sig.image()
		if err != nil {
			return err
		}
		m.logo = b
		m.logoType = kind
		html += fmt.Sprintf(`<img src="cid:signature@sema.local" width="%d" alt="">`, width)
	}
	m.HTML = before + html + after
	return nil
}
func (m Message) withLogo(kind, body string) (string, string, error) {
	var buf strings.Builder
	w := multipart.NewWriter(&buf)
	p, err := w.CreatePart(textproto.MIMEHeader{"Content-Type": {kind}})
	if err != nil {
		return "", "", err
	}
	if _, err := p.Write([]byte(body)); err != nil {
		return "", "", err
	}
	p, err = w.CreatePart(textproto.MIMEHeader{"Content-Type": {"image/" + m.logoType}, "Content-ID": {"<signature@sema.local>"}, "Content-Disposition": {"inline"}, "Content-Transfer-Encoding": {"base64"}})
	if err != nil {
		return "", "", err
	}
	for rest := m.logo; len(rest) > 0; {
		n := min(57, len(rest))
		if _, err := fmt.Fprint(p, base64.StdEncoding.EncodeToString(rest[:n]), "\r\n"); err != nil {
			return "", "", err
		}
		rest = rest[n:]
	}
	if err := w.Close(); err != nil {
		return "", "", err
	}
	return mime.FormatMediaType("multipart/related", map[string]string{"boundary": w.Boundary(), "type": "multipart/alternative"}), buf.String(), nil
}
