package ews

// Переходник: сеанс встроенного сервера IMAP (go-imap/v2/imapserver),
// который каждую команду выполняет запросами EWS. Почтовая часть Сёмы
// подключается к нему обычным клиентом IMAP и не знает, что на том конце.
//
// Сеанс один на соединение, команды приходят по очереди — замков внутри
// не нужно.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

// Options — то, что переходнику нужно кроме клиента.
type Options struct {
	Account       string // имя ящика: ключ номеров писем в Cache
	Cache         Cache
	BeforeRequest func() error
	// MIMECacheBytes — сколько писем целиком держать в памяти сеанса, чтобы
	// разбор тела и вложений не качал письмо дважды. 0 — 32 МБ.
	MIMECacheBytes int64
	// Для списка Desk достаточно имени из свойств. Полный адрес читаем при открытии.
	HeaderPreview  bool
	PreviewID      func(uid uint32, id string)
	PreviewFolders *PreviewFolders
}

// PreviewFolders is scoped to one mailbox configuration and one successful
// LIST. Its immutable directory is only reused for read-only Desk previews.
type PreviewFolders struct {
	snapshot atomic.Pointer[map[string]*gwFolder]
}

type gwFolder struct {
	name          string
	id            string
	attrs         []imap.MailboxAttr
	selectable    bool
	clientOnly    bool
	total, unread uint32
}

type selection struct {
	f        *gwFolder
	readOnly bool
	st       FolderState
	items    []Item // по возрастанию номера: номер позиции = индекс + 1
	deleted  map[string]bool
}

type gateway struct {
	ctx     context.Context
	c       *Client
	cache   Cache
	account string

	folders map[string]*gwFolder // имя IMAP → папка
	sel     *selection

	mime      map[string][]byte
	mimeOrder []string
	mimeSize  int64
	mimeMax   int64

	noMessageIDInSync bool
	headerPreview     bool
	previewID         func(uint32, string)
	previewFolders    *PreviewFolders
}

var _ imapserver.SessionMove = (*gateway)(nil)

func newGateway(ctx context.Context, c *Client, opts Options) *gateway {
	cache := opts.Cache
	if cache == nil {
		cache = NewMemoryCache()
	}
	max := opts.MIMECacheBytes
	if max <= 0 {
		max = 32 << 20
	}
	return &gateway{ctx: ctx, c: c, cache: cache, account: opts.Account, headerPreview: opts.HeaderPreview, previewID: opts.PreviewID, previewFolders: opts.PreviewFolders, mime: map[string][]byte{}, mimeMax: max}
}

// noErr — ответ NO с текстом: так ошибка доходит до клиента словами.
func noErr(format string, args ...any) error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Text: fmt.Sprintf(format, args...)}
}

// wrap превращает ошибку EWS в ответ NO с тем же текстом.
func wrap(err error) error {
	if err == nil {
		return nil
	}
	var ie *imap.Error
	if errors.As(err, &ie) {
		return err
	}
	return &imap.Error{Type: imap.StatusResponseTypeNo, Text: err.Error()}
}

func (g *gateway) Close() error             { return nil }
func (g *gateway) Login(_, _ string) error  { return nil }
func (g *gateway) Subscribe(string) error   { return nil }
func (g *gateway) Unsubscribe(string) error { return nil }
func (g *gateway) Unselect() error          { g.sel = nil; return nil }
func (g *gateway) Delete(string) error {
	return noErr("удаление папок Exchange через Сёму не поддерживается")
}
func (g *gateway) Poll(*imapserver.UpdateWriter, bool) error { return nil }

func (g *gateway) Rename(string, string, *imap.RenameOptions) error {
	return noErr("переименование папок Exchange через Сёму не поддерживается")
}

func (g *gateway) Idle(*imapserver.UpdateWriter, <-chan struct{}) error {
	return noErr("IDLE переходник не умеет")
}

// ---- папки ----

// specialAttr — атрибут SPECIAL-USE по распределённому имени папки.
var specialAttr = map[string]imap.MailboxAttr{
	FolderJunk:   imap.MailboxAttrJunk,
	FolderTrash:  imap.MailboxAttrTrash,
	FolderSent:   imap.MailboxAttrSent,
	FolderDrafts: imap.MailboxAttrDrafts,
}

// loadFolders читает дерево папок писем. Календарь, контакты, задачи,
// заметки и «Проблемы синхронизации» в него не входят: это не папки писем.
func (g *gateway) loadFolders() error {
	if g.folders != nil {
		return nil
	}
	if g.headerPreview && g.previewFolders != nil {
		if saved := g.previewFolders.snapshot.Load(); saved != nil {
			g.folders = *saved
			return nil
		}
	}
	special, err := g.c.GetFolders(g.ctx, FolderRoot, FolderInbox, FolderJunk, FolderTrash, FolderSent,
		FolderDrafts, FolderOutbox, FolderSync, FolderConflic, FolderLocal, FolderServer)
	if err != nil {
		return err
	}
	root, ok := special[FolderRoot]
	if !ok {
		return fmt.Errorf("Exchange не назвал корень почтовых папок")
	}
	all, err := g.c.FindFolders(g.ctx)
	if err != nil {
		return err
	}
	byID := map[string]Folder{}
	for _, f := range all {
		byID[f.ID] = f
	}
	kind := map[string]string{} // id → распределённое имя
	for name, f := range special {
		kind[f.ID] = name
	}
	skip := map[string]bool{}
	for _, name := range []string{FolderSync, FolderConflic, FolderLocal, FolderServer} {
		if f, ok := special[name]; ok {
			skip[f.ID] = true
		}
	}

	folders := map[string]*gwFolder{}
	for _, f := range all {
		if !clientMailClass(f.Class) {
			continue
		}
		path, ok := g.pathOf(f, byID, kind, skip, root.ID)
		if !ok {
			continue
		}
		gf := &gwFolder{name: path, id: f.ID, selectable: true, clientOnly: !mailClass(f.Class), total: uint32(max(0, f.Total)), unread: uint32(max(0, f.Unread))}
		switch kind[f.ID] {
		case FolderOutbox:
			// «Исходящие» — письма, которые ещё отправляются: разбирать их
			// нельзя, а почтовая часть пропускает \Noselect
			gf.selectable = false
			gf.attrs = append(gf.attrs, imap.MailboxAttrNoSelect)
		default:
			if a, ok := specialAttr[kind[f.ID]]; ok {
				gf.attrs = append(gf.attrs, a)
			}
		}
		folders[path] = gf
	}
	if _, ok := folders["INBOX"]; !ok {
		if in, ok := special[FolderInbox]; ok {
			folders["INBOX"] = &gwFolder{name: "INBOX", id: in.ID, selectable: true, total: uint32(max(0, in.Total)), unread: uint32(max(0, in.Unread))}
		}
	}
	g.folders = folders
	if g.headerPreview && g.previewFolders != nil {
		g.previewFolders.snapshot.CompareAndSwap(nil, &folders)
	}
	return nil
}

// Папки RSS и истории в приложении на Mac доступны по явному выбору.
// Обычный LIST для фонового разбора их не перечисляет.
func clientMailClass(class string) bool {
	return mailClass(class) || strings.HasPrefix(strings.ToLower(class), "ipf.note.")
}

func mailClass(class string) bool {
	return class == "" || class == "IPF.Note"
}

// pathOf — имя папки для IMAP: путь от корня через «/». «Входящие»
// называются INBOX, а их вложенные — INBOX/<имя>, как у IMAP самого
// Exchange. Косая черта в имени папки меняется на похожую, иначе путь
// разошёлся бы.
func (g *gateway) pathOf(f Folder, byID map[string]Folder, kind map[string]string, skip map[string]bool, rootID string) (string, bool) {
	var parts []string
	cur := f
	for depth := 0; depth < 32; depth++ {
		if skip[cur.ID] {
			return "", false
		}
		name := strings.ReplaceAll(strings.TrimSpace(cur.Name), "/", "／")
		if kind[cur.ID] == FolderInbox {
			name = "INBOX"
		}
		if name == "" {
			return "", false
		}
		parts = append(parts, name)
		if cur.ParentID == rootID {
			for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
				parts[i], parts[j] = parts[j], parts[i]
			}
			return strings.Join(parts, "/"), true
		}
		parent, ok := byID[cur.ParentID]
		if !ok || !clientMailClass(parent.Class) {
			return "", false
		}
		cur = parent
	}
	return "", false
}

func (g *gateway) folder(name string) (*gwFolder, error) {
	if err := g.loadFolders(); err != nil {
		return nil, wrap(err)
	}
	if strings.EqualFold(name, "INBOX") {
		name = "INBOX"
	} else if strings.HasPrefix(strings.ToUpper(name), "INBOX/") {
		name = "INBOX" + name[5:]
	}
	f, ok := g.folders[name]
	if !ok {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeNonExistent, Text: "нет такой папки: " + name}
	}
	return f, nil
}

func (g *gateway) List(w *imapserver.ListWriter, ref string, patterns []string, opts *imap.ListOptions) error {
	if len(patterns) == 0 || (len(patterns) == 1 && patterns[0] == "") {
		return w.WriteList(&imap.ListData{Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}, Delim: '/'})
	}
	if err := g.loadFolders(); err != nil {
		return wrap(err)
	}
	names := make([]string, 0, len(g.folders))
	for n := range g.folders {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, p := range patterns {
			if imapserver.MatchList(n, '/', ref, p) {
				f := g.folders[n]
				withStatus := opts != nil && opts.ReturnStatus != nil
				if f.clientOnly && !withStatus {
					break
				}
				data := &imap.ListData{Attrs: f.attrs, Delim: '/', Mailbox: n}
				if withStatus && f.selectable {
					st := opts.ReturnStatus
					if st.UIDNext || st.UIDValidity || st.NumRecent || st.NumDeleted || st.Size || st.HighestModSeq || st.AppendLimit {
						other, err := g.Status(n, st)
						if err != nil {
							return err
						}
						data.Status = other
					} else {
						data.Status = &imap.StatusData{Mailbox: n, NumUnseen: &f.unread, NumMessages: &f.total}
					}
				}
				if err := w.WriteList(data); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func (g *gateway) Create(name string, _ *imap.CreateOptions) error {
	if err := g.loadFolders(); err != nil {
		return wrap(err)
	}
	if _, ok := g.folders[name]; ok {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlreadyExists, Text: "папка уже есть: " + name}
	}
	parentID, leaf := FolderRoot, name
	if i := strings.LastIndex(name, "/"); i > 0 {
		p, err := g.folder(name[:i])
		if err != nil {
			return err
		}
		parentID, leaf = p.id, name[i+1:]
	}
	if _, err := g.c.CreateFolder(g.ctx, parentID, leaf); err != nil {
		return wrap(err)
	}
	g.folders = nil // перечитать: у новой папки свой id и место в дереве
	return nil
}

func (g *gateway) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	f, err := g.folder(name)
	if err != nil {
		return nil, err
	}
	data := &imap.StatusData{Mailbox: name}
	got, err := g.c.GetFolders(g.ctx, f.id)
	if err != nil {
		return nil, wrap(err)
	}
	info := got[f.id]
	if options.NumMessages {
		n := uint32(info.Total)
		data.NumMessages = &n
	}
	if options.NumUnseen {
		n := uint32(info.Unread)
		data.NumUnseen = &n
	}
	if options.UIDNext || options.UIDValidity {
		st, _, err := g.cache.LoadFolder(g.account, f.id)
		if err != nil {
			return nil, wrap(err)
		}
		data.UIDNext = imap.UID(st.Next)
		data.UIDValidity = st.Validity
	}
	return data, nil
}

// ---- выбранная папка ----

var stdFlags = []imap.Flag{imap.FlagSeen, imap.FlagFlagged, imap.FlagDeleted, imap.FlagDraft}

func (g *gateway) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	f, err := g.folder(name)
	if err != nil {
		return nil, err
	}
	if !f.selectable {
		return nil, noErr("папку %s выбрать нельзя", name)
	}
	st, items, err := g.sync(f)
	if err != nil {
		return nil, wrap(err)
	}
	g.sel = &selection{f: f, readOnly: options != nil && options.ReadOnly, st: st, items: items, deleted: map[string]bool{}}
	data := &imap.SelectData{
		Flags:          stdFlags,
		PermanentFlags: stdFlags,
		NumMessages:    uint32(len(items)),
		UIDNext:        imap.UID(st.Next),
		UIDValidity:    st.Validity,
	}
	for i, it := range items {
		if !it.Read {
			data.FirstUnseenSeqNum = uint32(i + 1)
			break
		}
	}
	return data, nil
}

// sync дочитывает изменения папки с прошлого раза и отдаёт её письма по
// возрастанию номера. Новые письма получают следующие номера в порядке
// прихода; письмо, перенесённое в папку, тоже новое — у него новый id.
func (g *gateway) sync(f *gwFolder) (FolderState, []Item, error) {
	defer lockFolder(g.account, f.id)()
	st, list, err := g.cache.LoadFolder(g.account, f.id)
	if err != nil {
		return st, nil, err
	}
	if st.Validity == 0 {
		st = FolderState{Validity: newValidity(0), Next: 1}
		list = nil
	}
	byID := make(map[string]Item, len(list))
	for _, it := range list {
		byID[it.ID] = it
		// следующий номер не меньше занятых: номер не выдаётся дважды,
		// даже если состояние когда-то записалось не то
		if it.UID >= st.Next {
			st.Next = it.UID + 1
		}
	}
	resets := 0
	for round := 0; round < 1000; round++ {
		page, err := g.c.SyncItems(g.ctx, f.id, st.Sync, !g.noMessageIDInSync)
		if err != nil {
			switch {
			case !g.noMessageIDInSync && propertyRefused(err):
				// сервер не отдаёт Message-ID в списке: спросим отдельно
				g.noMessageIDInSync = true
				round--
				continue
			case IsCode(err, "ErrorInvalidSyncStateData") && resets == 0:
				// место чтения устарело: номера начинаются заново, с новым
				// поколением — почтовая часть увидит смену и перечитает папку
				resets++
				if err := g.cache.ResetFolder(g.account, f.id); err != nil {
					return st, nil, err
				}
				st = FolderState{Validity: newValidity(st.Validity), Next: 1}
				byID = map[string]Item{}
				round--
				continue
			}
			return st, nil, err
		}
		var upsert []Item
		var drop []string
		sortItems(page.Created)
		for _, it := range append(page.Created, page.Updated...) {
			if old, ok := byID[it.ID]; ok {
				it.UID = old.UID
				if it.MessageID == "" {
					it.MessageID = old.MessageID
				}
			} else {
				it.UID = st.Next
				st.Next++
			}
			byID[it.ID] = it
			upsert = append(upsert, it)
		}
		for id, read := range page.Read {
			if it, ok := byID[id]; ok && it.Read != read {
				it.Read = read
				byID[id] = it
				upsert = append(upsert, it)
			}
		}
		for _, id := range page.Deleted {
			if _, ok := byID[id]; ok {
				delete(byID, id)
				drop = append(drop, id)
			}
		}
		if g.noMessageIDInSync {
			upsert = g.fillMessageIDs(upsert, byID)
		}
		st.Sync = page.State
		if err := g.cache.SaveFolder(g.account, f.id, st, upsert, drop); err != nil {
			return st, nil, err
		}
		if page.Last {
			break
		}
	}
	items := make([]Item, 0, len(byID))
	for _, it := range byID {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].UID < items[j].UID })
	return st, items, nil
}

// propertyRefused — сервер отказал из-за запрошенного свойства.
func propertyRefused(err error) bool {
	for _, code := range []string{"ErrorInvalidPropertyRequest", "ErrorInvalidPropertyForOperation", "ErrorInvalidPropertySet", "ErrorSchemaValidation"} {
		if IsCode(err, code) {
			return true
		}
	}
	return strings.Contains(err.Error(), "InternetMessageId")
}

func (g *gateway) fillMessageIDs(upsert []Item, byID map[string]Item) []Item {
	var ids []string
	for _, it := range upsert {
		if it.MessageID == "" {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		return upsert
	}
	got, err := g.c.GetItems(g.ctx, ids, false)
	if err != nil {
		log.Printf("ews: Message-ID писем не прочитались: %v", err)
		return upsert
	}
	for i, it := range upsert {
		if d, ok := got[it.ID]; ok && it.MessageID == "" {
			it.MessageID = d.MessageID
			upsert[i] = it
			byID[it.ID] = it
		}
	}
	return upsert
}

// newValidity — поколение номеров: время в секундах, но всегда больше
// прежнего, чтобы сброс в ту же секунду не дал прежнее значение.
func newValidity(prev uint32) uint32 {
	v := uint32(time.Now().Unix())
	if v <= prev {
		v = prev + 1
	}
	return v
}

func (g *gateway) selected() (*selection, error) {
	if g.sel == nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeBad, Text: "папка не выбрана"}
	}
	return g.sel, nil
}

// resolve — индексы писем выбранной папки по набору номеров позиций или UID.
func (s *selection) resolve(numSet imap.NumSet) []int {
	var out []int
	switch set := numSet.(type) {
	case imap.SeqSet:
		max := uint32(len(s.items))
		set = staticSeq(set, max)
		for i := range s.items {
			if set.Contains(uint32(i + 1)) {
				out = append(out, i)
			}
		}
	case imap.UIDSet:
		var max uint32
		if n := len(s.items); n > 0 {
			max = s.items[n-1].UID
		}
		set = staticUID(set, max)
		for i, it := range s.items {
			if set.Contains(imap.UID(it.UID)) {
				out = append(out, i)
			}
		}
	}
	return out
}

func staticSeq(set imap.SeqSet, max uint32) imap.SeqSet {
	out := make(imap.SeqSet, len(set))
	copy(out, set)
	for i := range out {
		staticRange(&out[i].Start, &out[i].Stop, max)
	}
	return out
}

func staticUID(set imap.UIDSet, max uint32) imap.UIDSet {
	out := make(imap.UIDSet, len(set))
	copy(out, set)
	for i := range out {
		staticRange((*uint32)(&out[i].Start), (*uint32)(&out[i].Stop), max)
	}
	return out
}

// staticRange подставляет «*» — последний номер — как в эталонном сервере.
func staticRange(start, stop *uint32, max uint32) {
	dyn := false
	if *start == 0 {
		*start, dyn = max, true
	}
	if *stop == 0 {
		*stop, dyn = max, true
	}
	if dyn && *start > *stop {
		*start, *stop = *stop, *start
	}
}

func (s *selection) flags(it Item) []imap.Flag {
	var out []imap.Flag
	if it.Read {
		out = append(out, imap.FlagSeen)
	}
	if it.Flagged {
		out = append(out, imap.FlagFlagged)
	}
	if it.Draft {
		out = append(out, imap.FlagDraft)
	}
	if s.deleted[it.ID] {
		out = append(out, imap.FlagDeleted)
	}
	return out
}

// ---- поиск ----

func (g *gateway) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	s, err := g.selected()
	if err != nil {
		return nil, err
	}
	var data imap.SearchData
	var seqs imap.SeqSet
	var uids imap.UIDSet
	for i, it := range s.items {
		ok, err := s.match(i, it, criteria)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		num := uint32(i + 1)
		if kind == imapserver.NumKindUID {
			num = it.UID
			uids.AddNum(imap.UID(it.UID))
		} else {
			seqs.AddNum(num)
		}
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		if num > data.Max {
			data.Max = num
		}
		data.Count++
	}
	if kind == imapserver.NumKindUID {
		data.All = uids
	} else {
		data.All = seqs
	}
	return &data, nil
}

// match — подходит ли письмо под условие. Ищем по тому, что лежит в
// списке папки: номера, дата получения, флаги, размер и Message-ID.
// Остальное (текст, другие заголовки) — отказ: почтовая часть на такой
// случай умеет обходить конверты сама.
func (s *selection) match(i int, it Item, c *imap.SearchCriteria) (bool, error) {
	for _, set := range c.SeqNum {
		static := staticSeq(set, uint32(len(s.items)))
		if !static.Contains(uint32(i + 1)) {
			return false, nil
		}
	}
	var maxUID uint32
	if n := len(s.items); n > 0 {
		maxUID = s.items[n-1].UID
	}
	for _, set := range c.UID {
		if !staticUID(set, maxUID).Contains(imap.UID(it.UID)) {
			return false, nil
		}
	}
	day := it.Received.UTC().Truncate(24 * time.Hour)
	if !c.Since.IsZero() && day.Before(c.Since.UTC().Truncate(24*time.Hour)) {
		return false, nil
	}
	if !c.Before.IsZero() && !day.Before(c.Before.UTC().Truncate(24*time.Hour)) {
		return false, nil
	}
	if !c.SentSince.IsZero() || !c.SentBefore.IsZero() || len(c.Body) > 0 || len(c.Text) > 0 {
		return false, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "переходник Exchange ищет только по дате получения, флагам, размеру и Message-ID"}
	}
	for _, h := range c.Header {
		if !strings.EqualFold(h.Key, "Message-ID") {
			return false, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "переходник Exchange ищет по заголовку только Message-ID"}
		}
		if !strings.Contains(strings.ToLower(it.MessageID), strings.ToLower(strings.TrimSpace(h.Value))) {
			return false, nil
		}
	}
	has := func(f imap.Flag) bool {
		for _, x := range s.flags(it) {
			if strings.EqualFold(string(x), string(f)) {
				return true
			}
		}
		return false
	}
	for _, f := range c.Flag {
		if !has(f) {
			return false, nil
		}
	}
	for _, f := range c.NotFlag {
		if has(f) {
			return false, nil
		}
	}
	if c.Larger > 0 && it.Size <= c.Larger {
		return false, nil
	}
	if c.Smaller > 0 && it.Size >= c.Smaller {
		return false, nil
	}
	for _, not := range c.Not {
		ok, err := s.match(i, it, &not)
		if err != nil || ok {
			return false, err
		}
	}
	for _, or := range c.Or {
		a, err := s.match(i, it, &or[0])
		if err != nil {
			return false, err
		}
		b, err := s.match(i, it, &or[1])
		if err != nil {
			return false, err
		}
		if !a && !b {
			return false, nil
		}
	}
	return true, nil
}

// ---- чтение писем ----

func (g *gateway) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	s, err := g.selected()
	if err != nil {
		return err
	}
	idx := s.resolve(numSet)
	if len(idx) == 0 {
		return nil
	}
	needMIME := options.BodyStructure != nil || len(options.BodySection) > 0 ||
		len(options.BinarySection) > 0 || len(options.BinarySectionSize) > 0
	ids := make([]string, len(idx))
	for k, i := range idx {
		ids[k] = s.items[i].ID
	}
	var props map[string]ItemData
	if needMIME {
		if err := g.loadMIME(ids); err != nil {
			return wrap(err)
		}
	} else if options.Envelope {
		if props, err = g.c.GetItems(g.ctx, ids, false); err != nil {
			return wrap(err)
		}
		// внутренний адрес Exchange (EX) вместо почтового — конверт из MIME
		var exch []string
		for id, d := range props {
			if !g.headerPreview && internalAddr(d) {
				exch = append(exch, id)
			}
		}
		if err := g.loadMIME(exch); err != nil {
			return wrap(err)
		}
	}
	// чтение тела без PEEK помечает письмо прочитанным, как в IMAP
	markSeen := false
	if !s.readOnly {
		for _, bs := range options.BodySection {
			if !bs.Peek {
				markSeen = true
			}
		}
	}
	if markSeen {
		if err := g.setRead(s, idx, true); err != nil {
			return wrap(err)
		}
	}

	for _, i := range idx {
		it := s.items[i]
		raw, haveMIME := g.mime[it.ID]
		if needMIME && !haveMIME {
			continue // письма уже нет на сервере
		}
		rw := w.CreateMessage(uint32(i + 1))
		rw.WriteUID(imap.UID(it.UID))
		if g.headerPreview && g.previewID != nil && options.Envelope {
			g.previewID(it.UID, it.ID)
		}
		if options.Flags {
			rw.WriteFlags(s.flags(it))
		}
		if options.InternalDate {
			rw.WriteInternalDate(it.Received)
		}
		if options.RFC822Size {
			size := it.Size
			if haveMIME {
				size = int64(len(raw))
			}
			rw.WriteRFC822Size(size)
		}
		if options.Envelope {
			switch {
			case haveMIME:
				rw.WriteEnvelope(mimeEnvelope(raw))
			default:
				if d, ok := props[it.ID]; ok {
					env := propsEnvelope(d)
					if g.headerPreview && len(env.From) == 0 && len(d.From) > 0 && d.From[0].Name != "" {
						env.From = []imap.Address{{Name: d.From[0].Name}}
					}
					rw.WriteEnvelope(env)
				} else {
					rw.WriteEnvelope(&imap.Envelope{MessageID: strings.Trim(it.MessageID, "<>"), Date: it.Received})
				}
			}
		}
		if options.BodyStructure != nil {
			rw.WriteBodyStructure(imapserver.ExtractBodyStructure(bytes.NewReader(raw)))
		}
		for _, bs := range options.BodySection {
			buf := imapserver.ExtractBodySection(bytes.NewReader(raw), bs)
			if err := writeAll(rw.WriteBodySection(bs, int64(len(buf))), buf); err != nil {
				return err
			}
		}
		for _, bs := range options.BinarySection {
			buf := imapserver.ExtractBinarySection(bytes.NewReader(raw), bs)
			if err := writeAll(rw.WriteBinarySection(bs, int64(len(buf))), buf); err != nil {
				return err
			}
		}
		for _, bs := range options.BinarySectionSize {
			rw.WriteBinarySectionSize(bs, imapserver.ExtractBinarySectionSize(bytes.NewReader(raw), bs))
		}
		if err := rw.Close(); err != nil {
			return err
		}
	}
	return nil
}

func writeAll(wc io.WriteCloser, buf []byte) error {
	_, werr := wc.Write(buf)
	cerr := wc.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// loadMIME докачивает в кэш сеанса письма, которых там нет.
func (g *gateway) loadMIME(ids []string) error {
	var need []string
	for _, id := range ids {
		if _, ok := g.mime[id]; !ok {
			need = append(need, id)
		}
	}
	if len(need) == 0 {
		return nil
	}
	got, err := g.c.GetItems(g.ctx, need, true)
	if err != nil {
		return err
	}
	for _, id := range need {
		if d, ok := got[id]; ok && len(d.MIME) > 0 {
			g.remember(id, d.MIME)
		}
	}
	return nil
}

// remember кладёт письмо в кэш и вытесняет старые сверх предела. Письма,
// нужные текущей выборке, вытесняются последними: они добавлены позже.
func (g *gateway) remember(id string, raw []byte) {
	g.mime[id] = raw
	g.mimeOrder = append(g.mimeOrder, id)
	g.mimeSize += int64(len(raw))
	for g.mimeSize > g.mimeMax && len(g.mimeOrder) > 1 {
		old := g.mimeOrder[0]
		g.mimeOrder = g.mimeOrder[1:]
		if b, ok := g.mime[old]; ok {
			g.mimeSize -= int64(len(b))
			delete(g.mime, old)
		}
	}
}

func internalAddr(d ItemData) bool {
	for _, list := range [][]Address{d.From, d.Sender, d.To, d.Cc, d.ReplyTo} {
		for _, a := range list {
			if a.Routing == "EX" || (a.Email != "" && !strings.Contains(a.Email, "@")) {
				return true
			}
		}
	}
	return false
}

func mimeEnvelope(raw []byte) *imap.Envelope {
	return imapserver.ExtractEnvelope(headerOf(raw))
}

// propsEnvelope — конверт из свойств письма: без скачивания тела.
func propsEnvelope(d ItemData) *imap.Envelope {
	date := d.Sent
	if date.IsZero() {
		date = d.Received
	}
	from := imapAddrs(d.From)
	sender := imapAddrs(d.Sender)
	if len(sender) == 0 {
		sender = from
	}
	replyTo := imapAddrs(d.ReplyTo)
	if len(replyTo) == 0 {
		replyTo = from
	}
	return &imap.Envelope{
		Date:      date,
		Subject:   d.Subject,
		From:      from,
		Sender:    sender,
		ReplyTo:   replyTo,
		To:        imapAddrs(d.To),
		Cc:        imapAddrs(d.Cc),
		Bcc:       imapAddrs(d.Bcc),
		InReplyTo: msgIDs(d.InReplyTo),
		MessageID: strings.Trim(strings.TrimSpace(d.MessageID), "<>"),
	}
}

func imapAddrs(list []Address) []imap.Address {
	var out []imap.Address
	for _, a := range list {
		mailbox, host, ok := strings.Cut(a.Email, "@")
		if !ok {
			continue
		}
		out = append(out, imap.Address{Name: a.Name, Mailbox: mailbox, Host: host})
	}
	return out
}

func msgIDs(s string) []string {
	var out []string
	for _, f := range strings.Fields(s) {
		if f = strings.Trim(f, "<>,"); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ---- изменения ----

func (g *gateway) Store(w *imapserver.FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, _ *imap.StoreOptions) error {
	s, err := g.selected()
	if err != nil {
		return err
	}
	if s.readOnly {
		return noErr("папка открыта только для чтения")
	}
	idx := s.resolve(numSet)
	want := func(f imap.Flag, cur bool) (bool, bool) {
		listed := false
		for _, x := range flags.Flags {
			if strings.EqualFold(string(x), string(f)) {
				listed = true
			}
		}
		switch flags.Op {
		case imap.StoreFlagsSet:
			return listed, listed != cur
		case imap.StoreFlagsAdd:
			return cur || listed, listed && !cur
		default: // StoreFlagsDel
			return cur && !listed, listed && cur
		}
	}
	var readOn, readOff, flagOn, flagOff []int
	for _, i := range idx {
		it := s.items[i]
		if v, changed := want(imap.FlagSeen, it.Read); changed {
			if v {
				readOn = append(readOn, i)
			} else {
				readOff = append(readOff, i)
			}
		}
		if v, changed := want(imap.FlagFlagged, it.Flagged); changed {
			if v {
				flagOn = append(flagOn, i)
			} else {
				flagOff = append(flagOff, i)
			}
		}
		if v, changed := want(imap.FlagDeleted, s.deleted[it.ID]); changed {
			if v {
				s.deleted[it.ID] = true
			} else {
				delete(s.deleted, it.ID)
			}
		}
	}
	if err := g.setRead(s, readOn, true); err != nil {
		return wrap(err)
	}
	if err := g.setRead(s, readOff, false); err != nil {
		return wrap(err)
	}
	if err := g.setFlag(s, flagOn, true); err != nil {
		return wrap(err)
	}
	if err := g.setFlag(s, flagOff, false); err != nil {
		return wrap(err)
	}
	if flags.Silent {
		return nil
	}
	for _, i := range idx {
		rw := w.CreateMessage(uint32(i + 1))
		rw.WriteUID(imap.UID(s.items[i].UID))
		rw.WriteFlags(s.flags(s.items[i]))
		if err := rw.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (g *gateway) refs(s *selection, idx []int) []Ref {
	out := make([]Ref, 0, len(idx))
	for _, i := range idx {
		out = append(out, Ref{ID: s.items[i].ID, Kind: s.items[i].Kind})
	}
	return out
}

func (g *gateway) setRead(s *selection, idx []int, read bool) error {
	var todo []int
	for _, i := range idx {
		if s.items[i].Read != read {
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	if err := g.c.SetRead(g.ctx, g.refs(s, todo), read); err != nil {
		return err
	}
	var upsert []Item
	for _, i := range todo {
		s.items[i].Read = read
		upsert = append(upsert, s.items[i])
	}
	return g.cache.UpdateItems(g.account, s.f.id, upsert, nil)
}

func (g *gateway) setFlag(s *selection, idx []int, on bool) error {
	if len(idx) == 0 {
		return nil
	}
	if err := g.c.SetFlag(g.ctx, g.refs(s, idx), on); err != nil {
		return err
	}
	var upsert []Item
	for _, i := range idx {
		s.items[i].Flagged = on
		upsert = append(upsert, s.items[i])
	}
	return g.cache.UpdateItems(g.account, s.f.id, upsert, nil)
}

// remove убирает письма из выбранной папки и сообщает клиенту номера
// позиций — от больших к меньшим, тогда сдвигать оставшиеся не нужно.
func (g *gateway) remove(s *selection, idx []int, expunge func(seq uint32) error) error {
	sort.Sort(sort.Reverse(sort.IntSlice(idx)))
	var drop []string
	for _, i := range idx {
		drop = append(drop, s.items[i].ID)
		delete(s.deleted, s.items[i].ID)
	}
	if err := g.cache.UpdateItems(g.account, s.f.id, nil, drop); err != nil {
		return err
	}
	for _, i := range idx {
		s.items = append(s.items[:i], s.items[i+1:]...)
		if err := expunge(uint32(i + 1)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gateway) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	s, err := g.selected()
	if err != nil {
		return err
	}
	if s.readOnly {
		return noErr("папка открыта только для чтения")
	}
	var idx []int
	var ids []string
	for i, it := range s.items {
		if !s.deleted[it.ID] {
			continue
		}
		if uids != nil && !uids.Contains(imap.UID(it.UID)) {
			continue
		}
		idx = append(idx, i)
		ids = append(ids, it.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	if err := g.c.Delete(g.ctx, ids); err != nil {
		return wrap(err)
	}
	return g.remove(s, idx, w.WriteExpunge)
}

func (g *gateway) Copy(numSet imap.NumSet, dest string) (*imap.CopyData, error) {
	s, err := g.selected()
	if err != nil {
		return nil, err
	}
	to, err := g.folder(dest)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "нет папки " + dest}
	}
	var ids []string
	for _, i := range s.resolve(numSet) {
		ids = append(ids, s.items[i].ID)
	}
	if _, err := g.c.Copy(g.ctx, ids, to.id); err != nil {
		return nil, wrap(err)
	}
	return nil, nil
}

func (g *gateway) Move(w *imapserver.MoveWriter, numSet imap.NumSet, dest string) error {
	s, err := g.selected()
	if err != nil {
		return err
	}
	if s.readOnly {
		return noErr("папка открыта только для чтения")
	}
	to, err := g.folder(dest)
	if err != nil {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "нет папки " + dest}
	}
	if to.id == s.f.id {
		return nil
	}
	idx := s.resolve(numSet)
	var ids []string
	for _, i := range idx {
		ids = append(ids, s.items[i].ID)
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := g.c.Move(g.ctx, ids, to.id); err != nil {
		return wrap(err)
	}
	// в папке назначения письма получат номера при её следующем выборе:
	// для Exchange это новые письма с новыми id
	return g.remove(s, idx, w.WriteExpunge)
}

func (g *gateway) Append(name string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	f, err := g.folder(name)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "нет папки " + name}
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	read, draft := false, false
	if options != nil {
		for _, fl := range options.Flags {
			switch {
			case strings.EqualFold(string(fl), string(imap.FlagSeen)):
				read = true
			case strings.EqualFold(string(fl), string(imap.FlagDraft)):
				draft = true
			}
		}
	}
	if _, err := g.c.CreateMIME(g.ctx, f.id, raw, read, draft); err != nil {
		return nil, wrap(err)
	}
	return nil, nil
}
