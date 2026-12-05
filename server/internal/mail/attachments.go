package mail

import (
	"encoding/base64"
	"fmt"
	"io"
	"mime/quotedprintable"
	"strings"

	"github.com/emersion/go-imap/v2"
)

type Attachment struct {
	Filename string
	MIME     string
	Data     []byte
}

// FetchAttachments скачивает вложения письма из INBOX (по частям BODYSTRUCTURE).
// maxSize — предел на одно вложение в байтах, крупнее — пропускаем.
func (s *Session) FetchAttachments(uid uint32, maxSize int64) ([]*Attachment, error) {
	return s.FetchAttachmentsIn("INBOX", uid, maxSize)
}

// FetchAttachmentsIn — вложения письма из произвольной папки (спам тоже).
func (s *Session) FetchAttachmentsIn(mailbox string, uid uint32, maxSize int64) ([]*Attachment, error) {
	if _, err := s.c.Select(mailbox, nil).Wait(); err != nil {
		return nil, err
	}
	return s.fetchAttachmentsSelected(uid, maxSize, -1)
}

func (s *Session) fetchAttachmentsSelected(uid uint32, maxSize, budget int64) ([]*Attachment, error) {
	if budget < 0 {
		budget = 1 << 62
	}
	parts, err := s.attachmentParts(uid)
	if err != nil {
		return nil, err
	}
	var out []*Attachment
	for _, part := range parts {
		if part.size > maxSize || part.size > budget {
			continue
		}
		file, err := s.fetchAttachmentPart(uid, part, maxSize)
		if err != nil {
			return out, err
		}
		if file == nil {
			continue
		}
		budget -= int64(len(file.Data))
		if budget < 0 {
			return out, fmt.Errorf("общий размер вложений превышает допустимый")
		}
		out = append(out, file)
	}
	return out, nil
}

type attachmentPart struct {
	path     []int
	filename string
	mime     string
	encoding string
	size     int64
}

func (s *Session) attachmentParts(uid uint32) ([]attachmentPart, error) {
	uidSet := imap.UIDSetNum(imap.UID(uid))
	msgs, err := s.c.Fetch(uidSet, &imap.FetchOptions{
		UID: true,
		// Extended обязателен: без него сервер не присылает Content-Disposition,
		// и вложения, у которых имя указано только там (а не в name= внутри
		// Content-Type), выглядят как части тела и молча теряются
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("fetch bodystructure: %w", err)
	}
	if len(msgs) == 0 || msgs[0].BodyStructure == nil {
		return nil, nil
	}

	var parts []attachmentPart
	msgs[0].BodyStructure.Walk(func(path []int, part imap.BodyStructure) bool {
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		name := sp.Filename()
		if name == "" {
			return true // не вложение (тело письма и т.п.)
		}
		parts = append(parts, attachmentPart{
			path:     append([]int(nil), path...),
			filename: name,
			mime:     strings.ToLower(sp.Type + "/" + sp.Subtype),
			encoding: strings.ToLower(sp.Encoding),
			size:     int64(sp.Size),
		})
		return true
	})

	return parts, nil
}

func (s *Session) fetchAttachmentPart(uid uint32, part attachmentPart, maxSize int64) (*Attachment, error) {
	section := &imap.FetchItemBodySection{Part: part.path, Peek: true,
		Partial: &imap.SectionPartial{Size: maxSize + 1}}
	msgs, err := s.c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID: true, BodySection: []*imap.FetchItemBodySection{section},
	}).Collect()
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	raw := msgs[0].FindBodySection(section)
	if int64(len(raw)) > maxSize {
		return nil, fmt.Errorf("вложение превышает допустимый размер")
	}
	data, err := decodeBody(raw, part.encoding)
	if err != nil {
		return nil, nil
	}
	return &Attachment{Filename: part.filename, MIME: part.mime, Data: data}, nil
}

func decodeBody(raw []byte, encoding string) ([]byte, error) {
	switch encoding {
	case "base64":
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(raw))
		return base64.StdEncoding.DecodeString(clean)
	case "quoted-printable":
		return io.ReadAll(quotedprintable.NewReader(strings.NewReader(string(raw))))
	default:
		return raw, nil
	}
}
