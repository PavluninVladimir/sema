package api

import (
	"crypto/sha256"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"path/filepath"
	"strings"
)

func (c *deskMailCache) preview(k deskMailKey) mail.FolderEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	var best mail.FolderEntry
	var newest int64
	for key, row := range c.items {
		if key.uid != 0 || key.folder != k.folder || key.source != k.source || row.value.validity != k.validity || row.value.loaded.UnixNano() < newest {
			continue
		}
		for _, it := range row.value.entries {
			if it.UID == k.uid {
				best = it
				newest = row.value.loaded.UnixNano()
				break
			}
		}
	}
	return best
}
func (s *Server) deskPictures(k deskMailKey, msg mail.FolderMessage) bool {
	if msg.ExchangeID == "" || len(msg.Parts) == 0 || msg.Pictures != nil {
		return false
	}
	cache := &s.deskData.mail
	cache.mu.Lock()
	row := cache.items[k]
	if row == nil || row.value.letter.ExchangeID != msg.ExchangeID {
		cache.mu.Unlock()
		return false
	}
	if row.picturesStarted {
		loading := row.value.picturesLoading
		cache.mu.Unlock()
		return loading
	}
	row.picturesStarted = true
	loaded := row.value.loaded
	row.value.picturesLoading = true
	cache.mu.Unlock()
	done := func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.items[k] == row && row.value.loaded == loaded {
			row.value.picturesLoading = false
		}
	}
	ids, wanted := inlineFiles(msg)
	if len(ids) == 0 {
		done()
		return false
	}
	go func() {
		defer done()
		pictures, n := s.inlinePictures(k, msg, ids, wanted)
		if pictures == nil {
			return
		}
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.items[k] != row || row.value.loaded != loaded || row.value.letter.ExchangeID != msg.ExchangeID || cache.bytes+n > deskMailBytes || row.value.letter.Pictures != nil {
			return
		}
		row.value.letter.Pictures = pictures
		row.size += n
		cache.bytes += n
	}()
	return true
}
func fileToken(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }
func (s *Server) deskExchangeAttachment(pos engine.MailPosition, index int, token string) (*mail.Attachment, error) {
	conf := s.eng.DeskMailConfigs()[pos.Account]
	if conf == nil {
		return nil, fmt.Errorf("ящик недоступен")
	}
	k := deskMailKey{deskMailboxKey(pos.Account, conf), pos.Folder, pos.Validity, pos.UID, 0, 0}
	c := &s.deskData.mail
	c.mu.Lock()
	var f mail.DeskPart
	if row := c.items[k]; row != nil && index >= 0 && index < len(row.value.letter.Parts) {
		f = row.value.letter.Parts[index]
	}
	c.mu.Unlock()
	if f.ID == "" || fileToken(f.ID) != token || f.Size > mail.MaxOutgoingBytes {
		return nil, fmt.Errorf("обновите письмо")
	}
	data, err := s.eng.DeskExchangeFiles(pos.Account, []string{f.ID}, mail.MaxOutgoingBytes)
	if err != nil {
		return nil, err
	}
	return &mail.Attachment{Filename: f.Name, MIME: f.Type, Data: data[f.ID]}, nil
}
func addDeskFiles(doc *Document, files []Component, parts []mail.DeskPart) {
	groups := [4][]Component{}
	for i, row := range files {
		kind := 0
		ext := strings.ToLower(filepath.Ext(row.Subtitle))
		if i < len(parts) && parts[i].Inline {
			kind = 1
		}
		if ext == ".p7s" || ext == ".sig" || i < len(parts) && strings.Contains(strings.ToLower(parts[i].Type), "pkcs7-signature") {
			kind = 2
		}
		if ext == ".p7m" {
			kind = 3
		}
		groups[kind] = append(groups[kind], row)
	}
	for i, title := range []string{"Вложения", "Изображения в письме", "Файлы подписи", "Оригинал S/MIME"} {
		if len(groups[i]) == 0 {
			continue
		}
		doc.Components = append(doc.Components, Component{Type: "section", ID: fmt.Sprintf("mail-parts-%d", i), Style: "mail-parts", Title: title, Children: groups[i], Expanded: i == 0 && len(groups[i]) <= 3})
	}
}

// Older archives keep filenames, but not every server's original Content-ID.
// Only match unambiguous exact names (including Outlook's name@domain form),
// and only within this message. Do not fetch a remote storage backend on open.
func (s *Server) archivedDeskPictures(id int64, msg *mail.FolderMessage) {
	files, err := s.eng.Store().AttachmentsOfMessage(id)
	if err != nil || len(files) == 0 {
		return
	}
	refs := mail.ReferencedImages(msg.Body.HTML)
	counts := map[string]int{}
	for _, f := range files {
		counts[mail.ContentID(f.Filename)]++
	}
	msg.Pictures = map[string]string{}
	left, budget := 1500<<10, int64(mail.PictureBudget)
	limit := mail.PictureLimit(msg.Body.HTML)
	for _, f := range files {
		part := mail.DeskPart{Name: f.Filename, Type: f.MIME, Size: f.Size}
		name := mail.ContentID(f.Filename)
		if (f.Storage == "" && f.Path != "" || f.Storage == "local" && f.Key != "") && f.Size > 0 {
			copy := *f
			copy.Mirror = ""
			f = &copy
			if len(files) == 1 && mail.SignedPart(f.Filename, f.MIME) && strings.TrimSpace(msg.Body.Text) == "" && f.Size <= mail.MaxSignedBytes {
				if raw, err := s.eng.FileBytes(f); err == nil {
					msg.ReadSigned(raw)
				}
			} else if len(refs) > 0 && counts[name] == 1 && f.Size <= mail.MaxPictureBytes && f.Size <= budget && strings.HasPrefix(strings.ToLower(f.MIME), "image/") {
				for cid := range refs {
					prefix, _, _ := strings.Cut(cid, "@")
					if cid != name && prefix != name {
						continue
					}
					part.Inline = true
					budget -= f.Size
					if raw, err := s.eng.FileBytes(f); err == nil {
						if uri := s.deskData.rendered.pictureFit(raw, limit); uri != "" && len(uri) <= left {
							msg.Pictures[cid] = uri
							left -= len(uri)
						}
					}
					break
				}
			}
		}
		msg.Parts = append(msg.Parts, part)
	}
}

func inlineFiles(msg mail.FolderMessage) ([]string, map[string]string) {
	refs := mail.ReferencedImages(msg.Body.HTML)
	wanted := map[string]string{}
	var ids []string
	var total int64
	for _, f := range msg.Parts {
		if refs[f.CID] && f.ID != "" && f.Size >= 0 && f.Size <= mail.MaxPictureBytes && total+f.Size <= mail.PictureBudget && len(ids) < 16 && (f.Type == "" || strings.HasPrefix(strings.ToLower(f.Type), "image/") || strings.EqualFold(f.Type, "application/octet-stream")) {
			wanted[f.ID] = f.CID
			ids = append(ids, f.ID)
			total += f.Size
		}
	}

	return ids, wanted
}
func (s *Server) inlinePictures(k deskMailKey, msg mail.FolderMessage, ids []string, wanted map[string]string) (map[string]string, int) {
	data := map[string][]byte{}
	var missing []string
	for _, id := range ids {
		for i, part := range msg.Parts {
			if part.ID == id && s.offlineTTL(k) > 0 {
				var file mail.Attachment
				if !s.eng.Store().DeskObject(k.source.name, attachmentKey(k, i), &file).IsZero() {
					data[id] = file.Data
				}
				break
			}
		}
		if _, ok := data[id]; !ok {
			missing = append(missing, id)
		}
	}
	var err error
	if len(missing) > 0 {
		var fetched map[string][]byte
		fetched, err = s.eng.DeskExchangeFiles(k.source.name, missing, mail.PictureBudget)
		for id, b := range fetched {
			data[id] = b
		}
	}
	if err != nil {
		return nil, 0
	}
	pictures := map[string]string{}
	n := 0
	limit := mail.PictureLimit(msg.Body.HTML)
	for _, id := range ids {
		if uri := mail.InlinePictureFit(data[id], limit); uri != "" && n+len(uri) <= 1500<<10 {
			pictures[wanted[id]] = uri
			n += len(uri)
		}
	}

	return pictures, n
}
