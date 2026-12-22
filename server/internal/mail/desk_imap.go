package mail

import (
	"fmt"
	"github.com/emersion/go-imap/v2"
	"strings"
)

// DeskOpen uses a single structure/envelope fetch followed by one batched
// PEEK for readable sections and small CID parts. Never fetch ordinary files.
func (s *Session) DeskOpen(folder string, uid, validity uint32) (FolderMessage, error) {
	var msg FolderMessage
	if err := s.checkFolderPosition(folder, validity, true); err != nil {
		return msg, err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	header := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: []string{"References", "List-Unsubscribe"}, Peek: true}
	rows, err := s.c.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true, Flags: true, BodyStructure: &imap.FetchItemBodyStructure{Extended: true}, BodySection: []*imap.FetchItemBodySection{header}}).Collect()
	if err != nil {
		return msg, err
	}
	if len(rows) == 0 || rows[0].BodyStructure == nil {
		return msg, fmt.Errorf("письмо перемещено или удалено, обновите список")
	}
	row := rows[0]
	msg.FolderEntry = folderEntry(row)
	msg.Refs, msg.ListUnsub = parseHeader(string(row.FindBodySection(header)))
	type pick struct {
		part                         *imap.FetchItemBodySection
		encoding, charset, kind, cid string
	}
	var picks []pick
	var sections []*imap.FetchItemBodySection
	found := map[string]bool{}
	var imageBytes int64
	row.BodyStructure.Walk(func(path []int, item imap.BodyStructure) bool {
		sp, ok := item.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		kind := strings.ToLower(sp.MediaType())
		cid := ContentID(sp.ID)
		name := sp.Filename()
		disp := ""
		if sp.Extended != nil && sp.Extended.Disposition != nil {
			disp = strings.ToLower(sp.Extended.Disposition.Value)
		}
		isPicture := strings.HasPrefix(kind, "image/") && cid != ""
		if name != "" {
			msg.FileNames = append(msg.FileNames, name)
			msg.Parts = append(msg.Parts, DeskPart{Name: name, Type: kind, CID: cid, Size: int64(sp.Size), Inline: isPicture && disp == "inline"})
		}
		size := int64(1 << 20)
		if SignedPart(name, kind) && !found["signed"] {
			if sp.Size == 0 || sp.Size > MaxSignedBytes*4/3+512<<10 {
				return true
			}
			found["signed"] = true
			size = int64(sp.Size)
			kind = "signed"
		} else if isPicture {
			size = int64(sp.Size)
			if size <= 0 || size > MaxPictureBytes*4/3+65536 || imageBytes+size > PictureBudget || len(picks) >= 16 {
				return true
			}
			imageBytes += size
		} else if (kind != "text/plain" && kind != "text/html") || found[kind] || disp == "attachment" || name != "" && disp != "inline" {
			return true
		}
		found[kind] = true
		sec := &imap.FetchItemBodySection{Part: append([]int(nil), path...), Peek: true, Partial: &imap.SectionPartial{Size: size}}
		if len(path) == 0 {
			sec.Specifier = imap.PartSpecifierText
		}
		charset := ""
		for k, v := range sp.Params {
			if strings.EqualFold(k, "charset") {
				charset = v
			}
		}
		sections = append(sections, sec)
		picks = append(picks, pick{sec, strings.ToLower(sp.Encoding), charset, kind, cid})
		return true
	})
	if len(picks) == 0 {
		return msg, nil
	}
	data, err := s.c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: sections}).Collect()
	if err != nil {
		return msg, err
	}
	if len(data) == 0 {
		return msg, fmt.Errorf("письмо больше недоступно")
	}
	for _, p := range picks {
		if !strings.HasPrefix(p.kind, "text/") {
			continue
		}
		raw, err := decodeBody(data[0].FindBodySection(p.part), p.encoding)
		if err != nil {
			continue
		}
		body := decodeCharset(raw, p.charset)
		if p.kind == "text/html" {
			msg.Body.HTML = body
		} else {
			msg.Body.Text = body
		}
	}
	if msg.Body.Text == "" {
		msg.Body.Text = TextFromHTML(msg.Body.HTML)
	}
	refs := ReferencedImages(msg.Body.HTML)
	for i, f := range msg.Parts {
		if refs[f.CID] {
			msg.Parts[i].Inline = true
		}
	}
	msg.Pictures = map[string]string{}
	limit := PictureLimit(msg.Body.HTML)
	size := 0
	for _, p := range picks {
		if !refs[p.cid] || !strings.HasPrefix(p.kind, "image/") {
			continue
		}
		raw, err := decodeBody(data[0].FindBodySection(p.part), p.encoding)
		if err != nil {
			continue
		}
		if uri := InlinePictureFit(raw, limit); uri != "" && size+len(uri) <= 1500<<10 {
			msg.Pictures[p.cid] = uri
			size += len(uri)
		}
	}
	if found["signed"] && len(msg.Parts) <= 1 && strings.TrimSpace(msg.Body.Text) == "" {
		for _, p := range picks {
			if p.kind == "signed" {
				raw, _ := decodeBody(data[0].FindBodySection(p.part), p.encoding)
				msg.ReadSigned(raw)
			}
		}
	}
	return msg, nil
}
