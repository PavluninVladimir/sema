package mail

import (
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// DeskOpen uses a single structure/envelope fetch followed by one batched
// PEEK for readable sections and small linked images. Never fetch ordinary files.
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
		part                    *imap.FetchItemBodySection
		encoding, charset, kind string
		location, cid           string
		file, group             int
	}
	var picks []pick
	var sections []*imap.FetchItemBodySection
	found := map[string]bool{}
	var imageBytes int64
	groups := map[int]int{}
	groupID := 0
	row.BodyStructure.Walk(func(path []int, item imap.BodyStructure) bool {
		sp, ok := item.(*imap.BodyStructureSinglePart)
		if !ok {
			// Walk is depth-first. Never resolve a URL against an unrelated MIME subtree.
			groups[len(path)+1] = groups[len(path)]
			if item.MediaType() == "multipart/related" {
				groupID++
				groups[len(path)+1] = groupID
			}
			return true
		}
		kind := strings.ToLower(sp.MediaType())
		cid := ContentID(sp.ID)
		name := sp.Filename()
		disp := ""
		if sp.Extended != nil && sp.Extended.Disposition != nil {
			disp = strings.ToLower(sp.Extended.Disposition.Value)
		}
		location := ""
		if sp.Extended != nil {
			location = sp.Extended.Location
		}
		isPicture := strings.HasPrefix(kind, "image/") && (cid != "" || location != "")
		file := -1
		if name != "" {
			file = len(msg.Parts)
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
		} else if kind == "text/calendar" {
			if found[kind] || disp == "attachment" || sp.Size > 512<<10 {
				return true
			}
			size = 512 << 10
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
		picks = append(picks, pick{part: sec, encoding: strings.ToLower(sp.Encoding), charset: charset, kind: kind, cid: cid, location: location, file: file, group: groups[len(path)]})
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
	var document, calendarText string
	var htmlGroup int
	for _, p := range picks {
		if !strings.HasPrefix(p.kind, "text/") {
			continue
		}
		raw, err := decodeBody(data[0].FindBodySection(p.part), p.encoding)
		if err != nil {
			continue
		}
		body := decodeCharset(raw, p.charset)
		if p.kind == "text/calendar" {
			reply := ParseCalendarReply(body)
			calendarText = reply.Text
			if msg.FromName == "" && msg.FromAddr == "" {
				msg.FromName = reply.Participant
			}
		} else if p.kind == "text/html" {
			msg.Body.HTML = body
			document = p.location
			htmlGroup = p.group
		} else {
			msg.Body.Text = body
		}
	}
	if msg.Body.Text == "" {
		msg.Body.Text = TextFromHTML(msg.Body.HTML)
	}
	msg.Body.ShowCalendarReply(calendarText)
	pictures := make([]DeskPart, len(picks))
	for i, p := range picks {
		if strings.HasPrefix(p.kind, "image/") && p.group == htmlGroup {
			pictures[i] = DeskPart{Type: p.kind, CID: p.cid, Location: p.location}
		}
	}
	msg.Body.HTML = BindLetterImages(msg.Body.HTML, document, pictures)
	refs := ReferencedImages(msg.Body.HTML)
	msg.Pictures = map[string]string{}
	limit := PictureLimit(msg.Body.HTML)
	size := 0
	for i, p := range picks {
		cid := pictures[i].CID
		if !refs[cid] {
			continue
		}
		if p.file >= 0 {
			msg.Parts[p.file].CID = cid
			msg.Parts[p.file].Inline = true
		}
		raw, err := decodeBody(data[0].FindBodySection(p.part), p.encoding)
		if err != nil {
			continue
		}
		if uri := InlinePictureFit(raw, limit); uri != "" && size+len(uri) <= 1500<<10 {
			msg.Pictures[cid] = uri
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
