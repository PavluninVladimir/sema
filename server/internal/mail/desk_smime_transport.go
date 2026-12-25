package mail

import (
	"bytes"
	"encoding/asn1"
	"encoding/pem"
	"io"
	"mime"
	"net/mail"
	"strings"
)

// Exchange может отдать бинарный контейнер, его текстовое представление
// или полную MIME-часть. Разворачиваем ровно одну транспортную оболочку.
// Вложение и подписанные байты при этом не изменяются.
func signedTransport(raw []byte) []byte {
	if len(raw) == 0 || len(raw) > MaxSignedBytes {
		return nil
	}
	switch {
	case raw[0] == 0x30:
		return raw
	case bytes.HasPrefix(bytes.TrimSpace(raw), []byte("-----BEGIN ")):
		block, tail := pem.Decode(raw)
		if block != nil && (block.Type == "PKCS7" || block.Type == "CMS") && len(bytes.TrimSpace(tail)) == 0 {
			return block.Bytes
		}
		return nil
	case bytes.HasPrefix(bytes.TrimSpace(raw), []byte("M")) && !bytes.Contains(raw[:min(len(raw), 128)], []byte(":")):
		data, err := decodeBody(raw, "base64")
		if err == nil {
			return data
		}
		return nil
	default:
		part, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		kind, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if err != nil || kind != "application/pkcs7-mime" && kind != "application/x-pkcs7-mime" {
			return nil
		}
		body, err := io.ReadAll(part.Body)
		if err != nil {
			return nil
		}
		data, err := decodeBody(body, strings.ToLower(strings.TrimSpace(part.Header.Get("Content-Transfer-Encoding"))))
		if err != nil {
			return nil
		}
		return data
	}
}

// Потоковые отправители используют BER с неопределённой длиной внешних
// блоков и разбивают тело на OCTET STRING. Для чтения стандартным ASN.1
// декодером собираем только эти блоки. Подпись здесь не проверяется.
func streamingEnvelope(raw []byte) []byte {
	budget := 16384
	out, rest, ok := streamingBlock(raw, 0, &budget)
	if !ok || len(rest) != 0 {
		return nil
	}
	return out
}

func streamingBlock(raw []byte, depth int, budget *int) ([]byte, []byte, bool) {
	if len(raw) < 2 || depth > 12 || *budget <= 0 || raw[0] == 0 {
		return nil, nil, false
	}
	*budget--
	tag := raw[0]
	if raw[1] != 0x80 {
		var item asn1.RawValue
		rest, err := asn1.Unmarshal(raw, &item)
		if err != nil {
			return nil, nil, false
		}
		return item.FullBytes, rest, true
	}
	switch tag {
	case 0x30, 0x31, 0xa0, 0xa1, 0x24:
	default:
		return nil, nil, false
	}
	raw = raw[2:]
	var contents bytes.Buffer
	for len(raw) >= 2 {
		if raw[0] == 0 && raw[1] == 0 {
			var out []byte
			var err error
			if tag == 0x24 {
				out, err = asn1.Marshal(contents.Bytes())
			} else {
				out, err = asn1.Marshal(asn1.RawValue{Class: int(tag >> 6), Tag: int(tag & 31), IsCompound: true, Bytes: contents.Bytes()})
			}
			return out, raw[2:], err == nil && len(out) <= MaxSignedBytes
		}
		child, rest, ok := streamingBlock(raw, depth+1, budget)
		if !ok {
			return nil, nil, false
		}
		if tag == 0x24 {
			var piece asn1.RawValue
			tail, err := asn1.Unmarshal(child, &piece)
			if err != nil || len(tail) != 0 || child[0] != 4 {
				return nil, nil, false
			}
			child = piece.Bytes
		}
		if contents.Len()+len(child) > MaxSignedBytes {
			return nil, nil, false
		}
		contents.Write(child)
		raw = rest
	}
	return nil, nil, false
}
