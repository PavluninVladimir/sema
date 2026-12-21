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
func (s *Server) deskPictures(k deskMailKey, msg mail.FolderMessage) {
	if msg.ExchangeID == "" || len(msg.Parts) == 0 {
		return
	}
	cache := &s.deskData.mail
	cache.mu.Lock()
	row := cache.items[k]
	if row == nil || row.picturesStarted || row.value.letter.ExchangeID != msg.ExchangeID {
		cache.mu.Unlock()
		return
	}
	row.picturesStarted = true
	cache.mu.Unlock()
	refs := mail.ReferencedImages(msg.Body.HTML)
	wanted := map[string]string{}
	var ids []string
	var total int64
	for _, f := range msg.Parts {
		if refs[f.CID] && f.ID != "" && f.Size > 0 && f.Size <= 512<<10 && total+f.Size <= 2<<20 && len(ids) < 16 && strings.HasPrefix(strings.ToLower(f.Type), "image/") {
			wanted[f.ID] = f.CID
			ids = append(ids, f.ID)
			total += f.Size
		}
	}
	if len(ids) == 0 {
		return
	}
	go func() {
		data, err := s.eng.DeskExchangeFiles(k.source.name, ids, 2<<20)
		if err != nil {
			return
		}
		pictures := map[string]string{}
		n := 0
		for _, id := range ids {
			if uri := mail.InlinePicture(data[id]); uri != "" && n+len(uri) < 1500<<10 {
				pictures[wanted[id]] = uri
				n += len(uri)
			}
		}
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.items[k] != row || row.value.letter.ExchangeID != msg.ExchangeID || cache.bytes+n > deskMailBytes || row.value.letter.Pictures != nil {
			return
		}
		row.value.letter.Pictures = pictures
		row.size += n
		cache.bytes += n
	}()
}
func fileToken(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }
func (s *Server) deskExchangeAttachment(pos engine.MailPosition, index int, token string) (*mail.Attachment, error) {
	conf := s.eng.DeskMailConfigs()[pos.Account]
	if conf == nil {
		return nil, fmt.Errorf("ящик недоступен")
	}
	k := deskMailKey{deskMailboxKey(pos.Account, conf), pos.Folder, pos.Validity, pos.UID, 0}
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
	groups := [3][]Component{}
	for i, row := range files {
		kind := 0
		ext := strings.ToLower(filepath.Ext(row.Subtitle))
		if i < len(parts) && parts[i].Inline {
			kind = 1
		}
		if ext == ".p7s" || ext == ".sig" || i < len(parts) && strings.Contains(strings.ToLower(parts[i].Type), "pkcs7-signature") {
			kind = 2
		}
		groups[kind] = append(groups[kind], row)
	}
	for i, title := range []string{"Вложения", "Изображения в письме", "Файлы подписи"} {
		if len(groups[i]) == 0 {
			continue
		}
		doc.Components = append(doc.Components, Component{Type: "section", ID: fmt.Sprintf("mail-parts-%d", i), Style: "mail-parts", Title: title, Children: groups[i], Expanded: i == 0 && len(groups[i]) <= 3})
	}
}
