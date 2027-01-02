package api

import (
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"io"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

// Только интерактивный Desk. В памяти одного профиля остаются заголовки
// просмотренных папок и открытые письма, без содержимого вложений.
type deskMailKey struct {
	source        deskSourceKey
	folder        string
	validity, uid uint32
	limit         int
	before        uint32
}
type deskMailValue struct {
	entries         []mail.FolderEntry
	validity        uint32
	total, next     uint32
	letter          mail.FolderMessage
	loaded          time.Time
	stale           bool
	picturesLoading bool
}
type deskCachedMail struct {
	value            deskMailValue
	used, next       time.Time
	size             int
	err              error
	ready            chan struct{}
	changed          bool
	picturesStarted  bool
	neighborsChecked time.Time
}
type deskMailCache struct {
	mu         sync.Mutex
	items      map[deskMailKey]*deskCachedMail
	pwaSenders map[deskMailKey]pwaOpenedSender
	bytes      int
	warming    int
}

const (
	deskMailSlots = 64
	deskMailBytes = 24 << 20
)

func (v deskMailValue) weight() int {
	n := 1024 + len(v.letter.Body.Text) + len(v.letter.Body.HTML)
	for _, f := range v.letter.Parts {
		n += len(f.Name) + len(f.ID) + len(f.CID) + len(f.Location) + len(f.Type) + 96
	}
	for _, pic := range v.letter.Pictures {
		n += len(pic)
	}
	for _, file := range v.letter.FileNames {
		n += len(file) + 16
	}
	add := func(m *mail.FolderEntry) {
		n += 512 + len(m.ExchangeID) + len(m.Subject) + len(m.FromAddr) + len(m.FromName) + len(m.MessageID) + len(m.ReplyTo) + len(m.ListUnsub)
		for _, group := range [][]string{m.To, m.Cc, m.Refs, m.InReplyTo} {
			for _, s := range group {
				n += 16 + len(s)
			}
		}
	}
	add(&v.letter.FolderEntry)
	for i := range v.entries {
		add(&v.entries[i])
	}
	return n
}

func (c *deskMailCache) remove(key deskMailKey) {
	c.bytes -= c.items[key].size
	delete(c.items, key)
}

func (c *deskMailCache) evict(keep deskMailKey) bool {
	var oldest *deskCachedMail
	var victim deskMailKey
	for k, row := range c.items {
		if k != keep && row.ready == nil && (oldest == nil || row.used.Before(oldest.used)) {
			oldest, victim = row, k
		}
	}
	if oldest == nil {
		return false
	}
	c.remove(victim)
	return true
}

func (c *deskMailCache) forget(name, folder string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.pwaSenders {
		if k.source.name == name && (folder == "" || k.folder == folder) {
			delete(c.pwaSenders, k)
		}
	}
	for k := range c.items {
		if k.source.name == name && (folder == "" || k.folder == folder) {
			c.remove(k)
		}
	}
}

func temporaryMailError(err error) bool {
	if errors.Is(err, ews.ErrLoginRefused) || errors.Is(err, ews.ErrForbidden) || ews.IsCode(err, "ErrorAccessDenied") {
		return false
	}
	var failure net.Error
	return errors.As(err, &failure) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// Первый явный запрос идёт в фоновом потоке клиента. При повторном
// посещении отдаём готовые данные, объединяя обращения к одному ключу.
func (c *deskMailCache) read(k deskMailKey, load func() (deskMailValue, error)) (deskMailValue, error) {
	c.mu.Lock()
	if c.items == nil {
		c.items = make(map[deskMailKey]*deskCachedMail)
	}
	now := time.Now()
	row := c.items[k]
	if row == nil {
		if len(c.items) >= deskMailSlots && !c.evict(k) {
			c.mu.Unlock()
			return deskMailValue{}, fmt.Errorf("Подождите завершения загрузки почты")
		}
		row = &deskCachedMail{}
		c.items[k] = row
	}
	row.used = now
	if now.Before(row.next) {
		v, err := row.value, row.err
		c.mu.Unlock()
		return v, err
	}
	if row.ready == nil {
		row.ready = make(chan struct{})
		go c.fetch(k, row, load)
	}
	if !row.value.loaded.IsZero() {
		v := row.value
		c.mu.Unlock()
		return v, nil
	}
	wait := row.ready
	c.mu.Unlock()
	<-wait
	c.mu.Lock()
	defer c.mu.Unlock()
	return row.value, row.err
}

func (c *deskMailCache) fetch(k deskMailKey, row *deskCachedMail, load func() (deskMailValue, error)) {
	v, err := load()
	size := v.weight()
	c.mu.Lock()
	defer c.mu.Unlock()
	close(row.ready)
	row.ready = nil
	if c.items[k] != row {
		row.value = deskMailValue{}
		row.err = fmt.Errorf("Папка изменилась. Обновите список")
		return
	}
	now := time.Now()
	if err != nil {
		row.next = now.Add(30 * time.Second)
		if k.before != 0 {
			row.next = time.Time{}
		}
		if !row.value.loaded.IsZero() && temporaryMailError(err) {
			row.value.stale = true
			return
		}
		c.bytes -= row.size
		row.value, row.err, row.size = deskMailValue{}, err, 0
		return
	}
	c.bytes -= row.size
	row.size = 0
	v.loaded = now
	row.value, row.err, row.next = v, nil, now.Add(time.Minute)
	if k.source.interval > 0 {
		row.next = now.Add(k.source.interval)
	}
	if k.uid != 0 {
		row.next = now.Add(5 * time.Minute)
	}
	if row.changed {
		row.next = time.Time{}
		row.changed = false
	}
	// При смене UIDVALIDITY старая позиция непригодна.
	if k.uid == 0 && k.before == 0 {
		for other := range c.items {
			if other.source == k.source && other.folder == k.folder && other.validity != 0 && other.validity != v.validity {
				c.remove(other)
			}
		}
	}
	if size > deskMailBytes {
		c.remove(k)
		return
	}
	for c.bytes+size > deskMailBytes {
		if !c.evict(k) {
			c.remove(k)
			return
		}
	}
	row.picturesStarted = false
	row.size = size
	c.bytes += size
}

func (s *Server) deskMailRead(key deskMailKey) (deskMailValue, error) {
	var directory *ews.PreviewFolders
	if key.uid == 0 {
		if result := s.deskData.folders.get(key.source, nil); result.problem == "" && len(result.items) > 0 {
			directory = result.items[0].directory
		}
	}
	return s.readDeskPage(key, directory)
}

func (s *Server) readDeskPage(key deskMailKey, directory *ews.PreviewFolders) (deskMailValue, error) {
	cache := &s.deskData.mail
	if routeErr := s.eng.RequireMailSource(key.source.name); routeErr != nil {
		cache.mu.Lock()
		row := cache.items[key]
		if row != nil && !row.value.loaded.IsZero() {
			value := row.value
			cache.mu.Unlock()
			return value, nil
		}
		cache.mu.Unlock()
		if s.offlineTTL(key) > 0 {
			if key.uid == 0 {
				if local, ok := s.savedPage(key); ok {
					return local, nil
				}
			} else if local, ok := s.savedMessage(key); ok {
				return deskMailValue{letter: local}, nil
			}
		}
		return deskMailValue{}, routeErr
	}
	cache.mu.Lock()
	cold := cache.items[key] == nil
	cache.mu.Unlock()
	if cold && key.uid == 0 && s.offlineTTL(key) > 0 {
		if local, ok := s.savedPage(key); ok {
			if key.before != 0 {
				return local, nil
			}
			// Первый экран доступен с диска, актуальность проверяет обычный fetch.
			cache.mu.Lock()
			if cache.items == nil {
				cache.items = make(map[deskMailKey]*deskCachedMail)
			}
			size := local.weight()
			if cache.items[key] == nil && len(cache.items) < deskMailSlots && cache.bytes+size <= deskMailBytes {
				cache.items[key] = &deskCachedMail{value: local, size: size}
				cache.bytes += size
			}
			cache.mu.Unlock()
		}
	}
	return cache.read(key, func() (deskMailValue, error) {
		return s.loadDeskPage(key, directory)
	})
}

func (s *Server) loadDeskPage(key deskMailKey, directory *ews.PreviewFolders) (deskMailValue, error) {
	pos := engine.MailPosition{Account: key.source.name, Folder: key.folder, Validity: key.validity, UID: key.uid}
	var v deskMailValue
	var err error
	if key.uid == 0 {
		pos.Before = key.before
		var page mail.HeaderPage
		page, err = s.eng.DeskFolder(pos, key.limit, directory)
		v.validity, v.entries, v.total, v.next = page.Validity, page.Entries, page.Total, page.Next
	} else {
		preview := s.deskData.mail.preview(key)
		if s.offlineTTL(key) > 0 {
			if saved, ok := s.savedMessage(key); ok {
				if preview.UID == key.uid {
					saved.Seen, saved.Starred = preview.Seen, preview.Starred
				}
				v.letter = saved
				return v, nil
			}
		}
		v.letter, err = s.eng.DeskReadLetter(pos, preview)
	}
	if err == nil {
		s.indexDeskMail(key, v)
	}
	return v, err
}

// Do this once per server fetch, not once per render or cache hit.
func (s *Server) indexDeskMail(key deskMailKey, v deskMailValue) {
	cfg := s.eng.DeskMailConfig(key.source.name)
	if cfg == nil || cfg.Skipped(key.folder) || deskMailboxKey(key.source.name, cfg) != key.source {
		return
	}
	ttl := 30 * 24 * time.Hour
	if cfg.KeepDays > 0 && cfg.KeepDays < 30 {
		ttl = time.Duration(cfg.KeepDays) * 24 * time.Hour
	}
	rows := make([]store.CoreItem, 0, len(v.entries)+1)
	add := func(it mail.FolderEntry, body string) {
		if it.MessageID == "" {
			return
		}
		rows = append(rows, store.CoreItem{Ref: it.MessageID, Title: strings.TrimSpace(it.Subject + " " + it.FromName + " " + it.FromAddr), Body: body})
	}
	if key.uid == 0 {
		for _, it := range v.entries {
			add(it, "")
		}
	} else {
		add(v.letter.FolderEntry, v.letter.Body.Text)
	}
	if err := s.eng.Store().IndexLiveMail(key.source.name, rows, ttl); err != nil {
		log.Print("Не удалось обновить локальный указатель писем")
	}
}

func (s *Server) deskPage(doc *Document, pos engine.MailPosition, limit int) (deskMailValue, error) {
	if doc.deskSource.name == "" || doc.deskSource.name != pos.Account {
		return deskMailValue{}, fmt.Errorf("Ящик недоступен")
	}
	key := deskMailKey{source: doc.deskSource, folder: pos.Folder, validity: pos.Validity, uid: pos.UID, limit: limit, before: pos.Before}
	value, err := s.deskMailRead(key)
	if err == nil && pos.UID != 0 && s.eng.RequireMailSource(pos.Account) == nil {
		value.picturesLoading = s.deskPictures(key, value.letter)
		// The attachment may have arrived between the cache read and the
		// check above. Don't return a stale body with the loading flag cleared.
		if !value.picturesLoading && value.letter.Pictures == nil && len(value.letter.Parts) > 0 {
			cache := &s.deskData.mail
			cache.mu.Lock()
			if row := cache.items[key]; row != nil && row.value.loaded == value.loaded && row.value.letter.ExchangeID == value.letter.ExchangeID {
				value.letter.Pictures = row.value.letter.Pictures
			}
			cache.mu.Unlock()
		}
		if !value.stale {
			s.deskData.mail.warmNeighbors(key, s.warmDeskLetter)
		}
	}
	if value.stale {
		doc.Notice = &Notice{Text: "Нет связи с ящиком. Показаны данные на " + value.loaded.Local().Format("02.01 15:04")}
	}
	// Сортировка и группировка должны работать с собственной копией страницы.
	value.entries = slices.Clone(value.entries)
	return value, err
}

func (s *Server) deskReloadFolder(screen string) (string, error) {
	kind, code, ok := strings.Cut(screen, "~")
	if !ok || (kind != mailClientScreen+"folder" && kind != mailClientScreen+"letter") {
		return "", fmt.Errorf("Выберите почтовую папку")
	}
	pos, err := parseClientPosition(code, kind == mailClientScreen+"letter")
	if err != nil || pos.Account == "" || pos.Folder == "" {
		return "", fmt.Errorf("Папка недоступна")
	}
	s.deskData.mail.forget(pos.Account, pos.Folder)
	s.deskData.folders.expireAccount(pos.Account)
	return screen, nil
}

// Update only immutable snapshots of the same UID generation. Evict a
// concurrent fetch so an earlier response cannot restore the old flag.
func (c *deskMailCache) appliedFlag(pos engine.MailPosition, op string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := func(v *mail.FolderEntry) {
		switch op {
		case "read", "unread":
			v.Seen = op == "read"
		case "star", "unstar":
			v.Starred = op == "star"
		}
	}
	for k, row := range c.items {
		if k.source.name != pos.Account || k.folder != pos.Folder || k.uid != 0 && k.uid != pos.UID {
			continue
		}
		if row.ready != nil {
			c.remove(k)
			continue
		}
		if k.uid != 0 {
			if k.validity == pos.Validity {
				set(&row.value.letter.FolderEntry)
			}
			continue
		}
		if row.value.validity != pos.Validity {
			continue
		}
		for i, v := range row.value.entries {
			if v.UID != pos.UID {
				continue
			}
			row.value.entries = slices.Clone(row.value.entries)
			set(&row.value.entries[i])
			break
		}
	}
}
