package ews

import (
	"sync"
	"time"
)

// Item — письмо папки, каким его помнит переходник: номер для IMAP и
// свойства, по которым идут поиск и флаги, без тела.
type Item struct {
	ID        string // ItemId Exchange
	Kind      string // Message, MeetingRequest, … — вид письма в EWS
	UID       uint32
	Received  time.Time
	Read      bool
	Flagged   bool
	Draft     bool
	MessageID string
	Size      int64
}

// FolderState — номерное хозяйство папки: поколение номеров, следующий
// номер и место, докуда дочитаны изменения Exchange.
type FolderState struct {
	Validity uint32
	Next     uint32
	Sync     string
}

// Cache хранит список писем папок между сеансами. Без него номера писем
// менялись бы при каждом подключении, а курсор чтения папки «на месте»
// терял бы смысл. Ключ папки — FolderId Exchange: переименование папки
// номеров не меняет, как RENAME в IMAP.
type Cache interface {
	// LoadFolder — состояние папки и её письма. Пустое состояние (Validity
	// 0) — папку ещё не видели.
	LoadFolder(account, folder string) (FolderState, []Item, error)
	// SaveFolder — новое состояние, изменённые и новые письма, ушедшие.
	// Зовётся только из чтения изменений, под замком папки.
	SaveFolder(account, folder string, st FolderState, upsert []Item, drop []string) error
	// UpdateItems правит флаги уже известных писем и убирает ушедшие, не
	// трогая состояния: его мог продвинуть другой сеанс того же ящика.
	// Письмо, которого в папке уже нет, не появляется снова.
	UpdateItems(account, folder string, update []Item, drop []string) error
	// ResetFolder забывает папку целиком: состояние изменений устарело, и
	// номера начинаются заново с новым поколением.
	ResetFolder(account, folder string) error
}

// MemoryCache — Cache в памяти процесса: для проверок и диагностики, где
// постоянство номеров между запусками не нужно.
type MemoryCache struct {
	mu      sync.Mutex
	folders map[string]*memFolder
}

type memFolder struct {
	st    FolderState
	items map[string]Item
}

func NewMemoryCache() *MemoryCache { return &MemoryCache{folders: map[string]*memFolder{}} }

func (m *MemoryCache) key(account, folder string) string { return account + "\x00" + folder }

func (m *MemoryCache) LoadFolder(account, folder string) (FolderState, []Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.folders[m.key(account, folder)]
	if f == nil {
		return FolderState{}, nil, nil
	}
	out := make([]Item, 0, len(f.items))
	for _, it := range f.items {
		out = append(out, it)
	}
	return f.st, out, nil
}

func (m *MemoryCache) SaveFolder(account, folder string, st FolderState, upsert []Item, drop []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.key(account, folder)
	f := m.folders[k]
	if f == nil {
		f = &memFolder{items: map[string]Item{}}
		m.folders[k] = f
	}
	f.st = st
	for _, it := range upsert {
		f.items[it.ID] = it
	}
	for _, id := range drop {
		delete(f.items, id)
	}
	return nil
}

func (m *MemoryCache) UpdateItems(account, folder string, update []Item, drop []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.folders[m.key(account, folder)]
	if f == nil {
		return nil
	}
	for _, it := range update {
		if _, ok := f.items[it.ID]; ok {
			f.items[it.ID] = it
		}
	}
	for _, id := range drop {
		delete(f.items, id)
	}
	return nil
}

func (m *MemoryCache) ResetFolder(account, folder string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.folders, m.key(account, folder))
	return nil
}

// folderLocks — замки папок на время чтения изменений: задачи почты
// открывают сеансы одного ящика одновременно, и два чтения с одного места
// раздали бы номера наперегонки.
var folderLocks sync.Map

func lockFolder(account, folder string) func() {
	v, _ := folderLocks.LoadOrStore(account+"\x00"+folder, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
