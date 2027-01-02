package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

// Пароль и период проверки меняются при переподключении. Постоянный
// адрес объекта зависит от ящика и источника, но не от этих настроек.
func offlineKey(k deskSourceKey, parts ...any) string {
	raw, _ := json.Marshal([]any{k.name, k.login, k.host, k.url, k.port, k.auth, parts})
	return fileToken(string(raw))
}
func folderKey(k deskMailKey) string { return offlineKey(k.source, "folder", k.folder) }
func letterKey(k deskMailKey) string {
	return offlineKey(k.source, "letter", k.folder, k.validity, k.uid)
}
func attachmentKey(k deskMailKey, index int) string {
	return offlineKey(k.source, "file", k.folder, k.validity, k.uid, index)
}

type savedHeader struct {
	mail.FolderEntry
	Exchange string
}
type savedFolder struct {
	Verified time.Time
	Validity uint32
	Rows     []savedHeader
}
type savedLetter struct {
	Message  mail.FolderMessage
	Exchange string
	Parts    []mail.DeskPart
	Pictures map[string]string
}

func (s *Server) offlineTTL(key deskMailKey) time.Duration {
	cfg := s.eng.DeskMailConfig(key.source.name)
	if cfg == nil || cfg.Skipped(key.folder) || deskMailboxKey(key.source.name, cfg) != key.source || !s.eng.Store().SecretsEncrypted() {
		return 0
	}
	if cfg.KeepDays > 0 && cfg.KeepDays < 30 {
		return time.Duration(cfg.KeepDays) * 24 * time.Hour
	}
	return 30 * 24 * time.Hour
}

func (s *Server) savedPage(k deskMailKey) (deskMailValue, bool) {
	var f savedFolder
	loaded := s.eng.Store().DeskObject(k.source.name, folderKey(k), &f)
	if loaded.IsZero() || k.limit <= 0 || k.validity != 0 && k.validity != f.Validity {
		return deskMailValue{}, false
	}
	v := deskMailValue{validity: f.Validity, total: uint32(len(f.Rows)), loaded: loaded}
	for _, r := range f.Rows {
		if k.before != 0 && r.UID >= k.before {
			continue
		}
		if len(v.entries) == k.limit {
			v.next = v.entries[len(v.entries)-1].UID
			break
		}
		r.ExchangeID = r.Exchange
		v.entries = append(v.entries, r.FolderEntry)
	}
	return v, true
}

func (s *Server) savedMessage(k deskMailKey) (mail.FolderMessage, bool) {
	var m savedLetter
	if s.eng.Store().DeskObject(k.source.name, letterKey(k), &m).IsZero() || m.Message.UID != k.uid {
		return mail.FolderMessage{}, false
	}
	m.Message.ExchangeID, m.Message.Parts, m.Message.Pictures = m.Exchange, m.Parts, m.Pictures
	return m.Message, true
}

// Один обход на ящик, ограниченное число фоновых запросов на пространство.
// Заголовки публикуются только целой папкой. Обрыв не стирает старый список.
func (s *Server) startMailHistory(scope deskSourceKey, folders []deskFolder) {
	d := &s.deskData
	ctx := d.syncer.parent
	if ctx == nil || ctx.Err() != nil || !s.eng.Store().SecretsEncrypted() {
		return
	}
	job := offlineKey(scope, "sync")
	if _, busy := d.offline.LoadOrStore(job, true); busy {
		return
	}
	go func() {
		defer d.offline.Delete(job)
		select {
		case d.warmSlots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-d.warmSlots }()
		for _, folder := range folders {
			if ctx.Err() != nil {
				return
			}
			key := deskMailKey{source: scope, folder: folder.name, limit: defaultRows}
			if s.offlineTTL(key) == 0 {
				continue
			}
			if err := s.syncMailFolder(ctx, key, folder.directory); err != nil && ctx.Err() == nil {
				log.Print("Не удалось обновить локальную копию папки. Повторим при синхронизации")
			}
		}
	}()
}

func (s *Server) syncMailFolder(ctx context.Context, key deskMailKey, dir *ews.PreviewFolders) error {
	st := s.eng.Store()
	ttl := s.offlineTTL(key)
	if ttl == 0 {
		return nil
	}
	// В отличие от окна, фоновый обход дожидается подтверждения первой
	// страницы от сервера, даже если на диске остался предыдущий снимок.
	cache := &s.deskData.mail
	first, err := s.readDeskPage(key, dir)
	cache.mu.Lock()
	row := cache.items[key]
	var ready chan struct{}
	if row != nil {
		ready = row.ready
	}
	cache.mu.Unlock()
	if ready != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ready:
		}
		cache.mu.Lock()
		if cache.items[key] != row {
			cache.mu.Unlock()
			return context.Canceled
		}
		first, err = row.value, row.err
		cache.mu.Unlock()
	}
	if err != nil {
		return err
	}
	if first.stale || first.validity == 0 {
		return nil
	}
	f := savedFolder{Validity: first.validity, Verified: time.Now()}
	var old savedFolder
	st.DeskObject(key.source.name, folderKey(key), &old)
	page := first
	seen := map[uint32]bool{}
	for {
		for _, entry := range page.entries {
			if entry.UID == 0 || seen[entry.UID] {
				continue
			}
			seen[entry.UID] = true
			f.Rows = append(f.Rows, savedHeader{entry, entry.ExchangeID})
		}
		if page.next == 0 {
			break
		}
		// Если новые письма только сдвинули границу, сохраняем прежний хвост.
		if old.Validity == f.Validity && time.Since(old.Verified) < time.Hour {
			for i, r := range old.Rows {
				if r.UID == page.next && len(f.Rows)+len(old.Rows)-i-1 == int(first.total) {
					f.Verified = old.Verified
					f.Rows = append(f.Rows, old.Rows[i+1:]...)
					page.next = 0
					break
				}
			}
			if page.next == 0 {
				break
			}
		}
		if ctx.Err() != nil || s.offlineTTL(key) == 0 {
			return context.Canceled
		}
		before := page.next
		next := key
		next.before, next.validity = before, f.Validity
		page, err = s.loadDeskPage(next, dir)
		if err != nil {
			return err
		}
		if page.validity != f.Validity || page.next >= before {
			return fmt.Errorf("изменилась папка")
		}
	}
	if len(f.Rows) != int(first.total) || s.offlineTTL(key) == 0 {
		return fmt.Errorf("изменился состав папки")
	}
	if err = st.SaveDeskObject(key.source.name, folderKey(key), ttl, f); err != nil {
		return err
	}
	var incomplete error
	for _, r := range f.Rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k := deskMailKey{source: key.source, folder: key.folder, validity: f.Validity, uid: r.UID}
		r.ExchangeID = r.Exchange
		if err := s.syncLetter(ctx, k, r.FolderEntry, ttl); err != nil {
			if temporaryMailError(err) || err == context.Canceled {
				return err
			}
			incomplete = err
		}
	}
	return incomplete
}

func (s *Server) syncLetter(ctx context.Context, k deskMailKey, entry mail.FolderEntry, ttl time.Duration) error {
	st := s.eng.Store()
	name := k.source.name
	pos := engine.MailPosition{Account: name, Folder: k.folder, Validity: k.validity, UID: k.uid}
	done := offlineKey(k.source, "complete", k.folder, k.validity, k.uid)
	if st.HasDeskObject(name, done) {
		return nil
	}
	msg, ok := s.savedMessage(k)
	if !ok {
		if s.offlineTTL(k) == 0 {
			return context.Canceled
		}
		var err error
		msg, err = s.eng.DeskReadLetter(pos, entry)
		if err != nil {
			return err
		}
		if ctx.Err() != nil || msg.UID != k.uid || s.offlineTTL(k) == 0 {
			return context.Canceled
		}
		if err := st.SaveDeskObject(name, letterKey(k), ttl, savedLetter{msg, msg.ExchangeID, msg.Parts, msg.Pictures}); err != nil {
			return err
		}
	}
	var incomplete error
	for i := range msg.FileNames {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		id := attachmentKey(k, i)
		if st.HasDeskObject(name, id) {
			continue
		}
		var file *mail.Attachment
		var err error
		var part mail.DeskPart
		if i < len(msg.Parts) {
			part = msg.Parts[i]
		}
		if part.Size > mail.MaxOutgoingBytes {
			continue
		}
		if part.ID != "" {
			data, e := s.eng.DeskExchangeFiles(name, []string{part.ID}, mail.MaxOutgoingBytes)
			if e != nil {
				incomplete = e
				continue
			}
			if b, found := data[part.ID]; found {
				file = &mail.Attachment{Filename: part.Name, MIME: part.Type, Data: b}
			}
		} else {
			file, err = s.eng.ClientFolderAttachment(pos, i)
		}
		if err != nil {
			incomplete = err
			continue
		}
		if file == nil {
			incomplete = fmt.Errorf("нет файла")
			continue
		}
		if len(file.Data) <= mail.MaxOutgoingBytes && s.offlineTTL(k) > 0 {
			if err := st.SaveDeskObject(name, id, ttl, file); err != nil {
				return err
			}
		}
	}
	if incomplete != nil {
		return incomplete
	}
	if !s.currentMailbox(k.source) {
		return context.Canceled
	}
	return st.SaveDeskObject(name, done, ttl/2, true)
}

func (s *Server) localAttachment(pos engine.MailPosition, index int, token string) *mail.Attachment {
	cfg := s.eng.DeskMailConfig(pos.Account)
	if cfg == nil || cfg.Skipped(pos.Folder) {
		return nil
	}
	k := deskMailKey{source: deskMailboxKey(pos.Account, cfg), folder: pos.Folder, validity: pos.Validity, uid: pos.UID}
	msg, ok := s.savedMessage(k)
	if !ok || index < 0 || index >= len(msg.FileNames) {
		return nil
	}
	expected := ""
	if index < len(msg.Parts) && msg.Parts[index].ID != "" {
		expected = fileToken(msg.Parts[index].ID)
	}
	if expected != token {
		return nil
	}
	var file mail.Attachment
	if s.eng.Store().DeskObject(pos.Account, attachmentKey(k, index), &file).IsZero() {
		return nil
	}
	return &file
}
