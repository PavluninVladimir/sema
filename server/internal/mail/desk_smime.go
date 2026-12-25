package mail

import (
	"bytes"
	"encoding/asn1"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
)

const MaxSignedBytes = 8 << 20
const signedUnreadable = "Не удалось прочитать письмо S/MIME. Оригинал доступен во вложениях."

func SignedPart(name, typ string) bool {
	kind, _, _ := mime.ParseMediaType(typ)
	return strings.EqualFold(name, "smime.p7m") || (name == "" && (kind == "application/pkcs7-mime" || kind == "application/x-pkcs7-mime"))
}

// Only read encapsulated public content (CMS ContentInfo, SignedData, id-data).
// No certificate trust or signature status is inferred from this envelope.
// Certificates, CRLs and signer information are never interpreted as message data.
type cmsEnvelope struct {
	Type    asn1.ObjectIdentifier
	Content asn1.RawValue `asn1:"explicit,optional,tag:0"`
}
type signedEnvelope struct {
	Version      int
	Digests      asn1.RawValue `asn1:"set"`
	Content      cmsEnvelope
	Certificates asn1.RawValue `asn1:"optional,tag:0"`
	Revocations  asn1.RawValue `asn1:"optional,tag:1"`
	Signers      asn1.RawValue `asn1:"set"`
}

func (msg *FolderMessage) SignedTooLarge() {
	msg.SecurityNote = "Письмо S/MIME больше 8 МиБ. Откройте оригинал во вложениях."
}

func (msg *FolderMessage) ReadSigned(raw []byte) {
	msg.SecurityNote = signedUnreadable
	if len(raw) == 0 {
		msg.SecurityNote = "Не удалось загрузить содержимое S/MIME. Попробуйте открыть исходное вложение ещё раз."
		return
	}
	if len(raw) > MaxSignedBytes {
		msg.SignedTooLarge()
		return
	}
	raw = signedTransport(raw)
	if len(raw) >= 2 && raw[0] == 0x30 && raw[1] == 0x80 {
		raw = streamingEnvelope(raw)
	}
	var outer cmsEnvelope
	rest, err := asn1.Unmarshal(raw, &outer)
	if err != nil || len(rest) != 0 {
		return
	}
	switch outer.Type.String() {
	case "1.2.840.113549.1.7.3", "1.2.840.113549.1.7.6", "1.2.840.113549.1.9.16.1.23":
		msg.SecurityNote = "Письмо зашифровано. Откройте оригинал S/MIME в почтовой программе с вашим сертификатом."
		return
	case "1.2.840.113549.1.7.2":
	default:
		return
	}
	var inner signedEnvelope
	rest, err = asn1.Unmarshal(outer.Content.Bytes, &inner)
	if err != nil || len(rest) != 0 || inner.Content.Type.String() != "1.2.840.113549.1.7.1" || len(inner.Signers.Bytes) == 0 {
		return
	}
	var body []byte
	rest, err = asn1.Unmarshal(inner.Content.Content.Bytes, &body)
	if err != nil || len(rest) != 0 {
		return
	}
	part, err := mail.ReadMessage(bytes.NewReader(body))
	if err != nil {
		return
	}
	view := signedReader{images: map[string][]byte{}}
	if view.read(textproto.MIMEHeader(part.Header), part.Body, 0) != nil {
		return
	}
	if view.body.Text == "" {
		view.body.Text = TextFromHTML(view.body.HTML)
	}
	if view.body.HTML == "" && view.body.Text == "" {
		return
	}
	pics := map[string]string{}
	left := 1500 << 10
	limit := PictureLimit(view.body.HTML)
	for cid := range ReferencedImages(view.body.HTML) {
		if data := view.images[cid]; len(data) > 0 {
			if image := InlinePictureFit(data, limit); image != "" && len(image) <= left {
				pics[cid] = image
				left -= len(image)
			}
		}
	}
	msg.Body, msg.Pictures = view.body, pics
	msg.SecurityNote = "S/MIME · Подпись не проверена"
}

type signedReader struct {
	body              RichBody
	images            map[string][]byte
	count, imageBytes int
	group, htmlGroup  int
	document          string
	related           []signedPicture
}

type signedPicture struct {
	part  DeskPart
	group int
	data  []byte
}

func (s *signedReader) read(h textproto.MIMEHeader, r io.Reader, depth int) error {
	if err := s.readPart(h, r, depth); err != nil {
		return err
	}
	var parts []DeskPart
	var data [][]byte
	for _, pic := range s.related {
		if pic.group == s.htmlGroup {
			parts = append(parts, pic.part)
			data = append(data, pic.data)
		}
	}
	s.body.HTML = BindLetterImages(s.body.HTML, s.document, parts)
	for i, p := range parts {
		if p.CID != "" {
			s.images[p.CID] = data[i]
		}
	}
	return nil
}

func (s *signedReader) readPart(h textproto.MIMEHeader, r io.Reader, depth int) error {
	s.count++
	if depth > 10 || s.count > 128 {
		return fmt.Errorf("слишком много частей MIME")
	}
	typ, params, _ := mime.ParseMediaType(h.Get("Content-Type"))
	if typ == "" {
		typ = "text/plain"
	}
	disp, _, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if strings.HasPrefix(typ, "multipart/") {
		if params["boundary"] == "" || disp == "attachment" {
			return nil
		}
		if typ == "multipart/related" {
			outer := s.group
			s.group = s.count
			defer func() { s.group = outer }()
		}
		multi := multipart.NewReader(r, params["boundary"])
		for {
			p, err := multi.NextRawPart()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if err = s.readPart(p.Header, p, depth+1); err != nil {
				return err
			}
		}
	}
	cid := ContentID(h.Get("Content-ID"))
	location := h.Get("Content-Location")
	image := strings.HasPrefix(typ, "image/") && (cid != "" || location != "") && len(s.related) < 24
	if !image && (disp == "attachment" || (typ != "text/plain" && typ != "text/html")) {
		return nil
	}
	limit := 2 << 20
	if image {
		limit = MaxPictureBytes*4/3 + 65536
	}
	buf, err := io.ReadAll(io.LimitReader(r, int64(limit+1)))
	if err != nil || len(buf) > limit {
		return nil
	}
	data, err := decodeBody(buf, strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))))
	if err != nil {
		return nil
	}
	if image {
		if len(data) <= MaxPictureBytes && s.imageBytes+len(data) <= PictureBudget {
			s.related = append(s.related, signedPicture{part: DeskPart{Type: typ, CID: cid, Location: location}, group: s.group, data: data})
			s.imageBytes += len(data)
		}
	} else if len(data) <= 1<<20 {
		text := decodeCharset(data, params["charset"])
		if typ == "text/html" && s.body.HTML == "" {
			s.body.HTML = text
			s.document = location
			s.htmlGroup = s.group
		}
		if typ == "text/plain" && s.body.Text == "" {
			s.body.Text = text
		}
	}
	return nil
}
