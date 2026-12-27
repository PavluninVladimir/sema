// Package ewstest — поддельный Exchange для тестов: отвечает на те запросы
// EWS, которые шлёт переходник, и хранит папки и письма в памяти. Вход —
// Basic с заданными логином и паролем; неверный — 401, как у настоящего.
package ewstest

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server — поддельный Exchange.
type Server struct {
	*httptest.Server
	Login    string
	Password string

	// PageSize — сколько изменений отдавать за один SyncFolderItems.
	PageSize int
	// RejectMessageIDInSync — сервер, который не отдаёт Message-ID в списке
	// изменений папки (проверка запасного пути).
	RejectMessageIDInSync bool

	mu       sync.Mutex
	folders  map[string]*Folder
	dist     map[string]string
	items    map[string]*Item
	states   map[string]map[string]itemMark
	nextID   int
	ops      []string
	refusals int
	sent     [][]byte
	sentBcc  [][]string
}

// Folder — папка поддельного Exchange.
type Folder struct {
	ID, Parent, Name, Class string
}

// Item — письмо поддельного Exchange.
type Item struct {
	ID       string
	Folder   string
	MIME     []byte
	Read     bool
	Flagged  bool
	Draft    bool
	Received time.Time
	Version  int
	Deleted  bool // мягко удалено: в папках не видно
}

type itemMark struct {
	version int
	read    bool
}

// New поднимает сервер с обычным набором папок: корень, «Входящие»,
// «Нежелательная почта», «Удаленные», «Отправленные», «Черновики»,
// «Исходящие», «Проблемы синхронизации», календарь и контакты.
func New(login, password string) *Server {
	s := &Server{Login: login, Password: password, PageSize: 512,
		folders: map[string]*Folder{}, dist: map[string]string{}, items: map[string]*Item{},
		states: map[string]map[string]itemMark{}}
	root := s.addFolder("", "Верхний уровень хранилища", "IPF.Note", "msgfolderroot")
	s.addFolder(root, "Входящие", "IPF.Note", "inbox")
	s.addFolder(root, "Нежелательная почта", "IPF.Note", "junkemail")
	s.addFolder(root, "Удаленные", "IPF.Note", "deleteditems")
	s.addFolder(root, "Отправленные", "IPF.Note", "sentitems")
	s.addFolder(root, "Черновики", "IPF.Note", "drafts")
	s.addFolder(root, "Исходящие", "IPF.Note", "outbox")
	sync := s.addFolder(root, "Проблемы синхронизации", "IPF.Note", "syncissues")
	s.addFolder(sync, "Конфликты", "IPF.Note", "conflicts")
	s.addFolder(root, "Календарь", "IPF.Appointment", "calendar")
	s.addFolder(root, "Контакты", "IPF.Contact", "contacts")
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// URL — адрес EWS поддельного сервера.
func (s *Server) URL() string { return s.Server.URL + "/EWS/Exchange.asmx" }

func (s *Server) id(prefix string) string {
	s.nextID++
	// настоящие id длинные и в base64; здесь — узнаваемые, но тоже с «=»
	return fmt.Sprintf("AAMk%s%04d==", prefix, s.nextID)
}

func (s *Server) addFolder(parent, name, class, dist string) string {
	id := s.id("F")
	s.folders[id] = &Folder{ID: id, Parent: parent, Name: name, Class: class}
	if dist != "" {
		s.dist[dist] = id
	}
	return id
}

// AddFolder заводит папку писем под parent (распределённое имя или id).
func (s *Server) AddFolder(parent, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addFolder(s.resolve(parent), name, "IPF.Note", "")
}

func (s *Server) resolve(id string) string {
	if v, ok := s.dist[id]; ok {
		return v
	}
	return id
}

// Message — простое письмо для тестов.
func Message(messageID, from, to, subject, body string) string {
	return "Message-ID: <" + messageID + ">\r\nFrom: " + from + "\r\nTo: " + to +
		"\r\nSubject: " + subject + "\r\nDate: Mon, 14 Dec 2026 10:00:00 +0300\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
}

// AddMessage кладёт письмо в папку и возвращает его id.
func (s *Server) AddMessage(folder, mime string, read bool, received time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.id("I")
	s.items[id] = &Item{ID: id, Folder: s.resolve(folder), MIME: []byte(mime), Read: read, Received: received, Version: 1}
	return id
}

// Item — копия письма по id (nil — нет такого).
func (s *Server) Item(id string) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it, ok := s.items[id]; ok {
		c := *it
		return &c
	}
	return nil
}

// InFolder — письма папки (без мягко удалённых), по дате получения.
func (s *Server) InFolder(folder string) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inFolder(s.resolve(folder))
}

func (s *Server) inFolder(folder string) []Item {
	var out []Item
	for _, it := range s.items {
		if it.Folder == folder && !it.Deleted {
			out = append(out, *it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Received.Equal(out[j].Received) {
			return out[i].Received.Before(out[j].Received)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// FolderID — id папки по распределённому имени.
func (s *Server) FolderID(dist string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dist[dist]
}

// Ops — операции EWS, которые пришли, по порядку.
func (s *Server) Ops() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ops...)
}

// ResetOps забывает пришедшие операции.
func (s *Server) ResetOps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops = nil
}

// Refusals — сколько раз сервер отказал во входе.
func (s *Server) Refusals() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refusals
}

// Sent — письма, отправленные через SendAndSaveCopy.
func (s *Server) Sent() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.sent...)
}

// SentBcc — скрытые адресаты каждого отправленного письма.
func (s *Server) SentBcc() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.sentBcc...)
}

// SetRead меняет прочитанность на сервере (как будто человек открыл письмо).
func (s *Server) SetRead(id string, read bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it, ok := s.items[id]; ok {
		it.Read = read
	}
}

// MoveItem переносит письмо на сервере руками человека: у письма новый id.
func (s *Server) MoveItem(id, folder string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.move(id, s.resolve(folder))
}

func (s *Server) move(id, folder string) string {
	it, ok := s.items[id]
	if !ok || it.Deleted {
		return ""
	}
	nid := s.id("I")
	c := *it
	c.ID, c.Folder, c.Version = nid, folder, 1
	delete(s.items, id)
	s.items[nid] = &c
	return nid
}

// ---- запросы ----

type request struct {
	Body struct {
		Op struct {
			XMLName xml.Name
			Attrs   []xml.Attr `xml:",any,attr"`
			Inner   []byte     `xml:",innerxml"`
		} `xml:",any"`
	} `xml:"Body"`
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != s.Login || pass != s.Password {
		s.mu.Lock()
		s.refusals++
		s.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req request
	if err := xml.Unmarshal(raw, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	op := req.Body.Op.XMLName.Local
	attrs := map[string]string{}
	for _, a := range req.Body.Op.Attrs {
		attrs[a.Name.Local] = a.Value
	}
	s.mu.Lock()
	s.ops = append(s.ops, op)
	body := s.dispatch(op, attrs, req.Body.Op.Inner)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+
		`<m:`+op+`Response xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><m:ResponseMessages>`+
		body+`</m:ResponseMessages></m:`+op+`Response></s:Body></s:Envelope>`)
}

type idRef struct {
	ID string `xml:"Id,attr"`
}

type folderRefs struct {
	Dist []idRef `xml:"DistinguishedFolderId"`
	IDs  []idRef `xml:"FolderId"`
}

func (f folderRefs) first() string {
	if len(f.Dist) > 0 {
		return f.Dist[0].ID
	}
	if len(f.IDs) > 0 {
		return f.IDs[0].ID
	}
	return ""
}

type opBody struct {
	FolderIds       folderRefs `xml:"FolderIds"`
	ParentFolderIds folderRefs `xml:"ParentFolderIds"`
	ParentFolderId  folderRefs `xml:"ParentFolderId"`
	SyncFolderId    folderRefs `xml:"SyncFolderId"`
	ToFolderId      folderRefs `xml:"ToFolderId"`
	SavedFolder     folderRefs `xml:"SavedItemFolderId"`
	SyncState       string     `xml:"SyncState"`
	View            struct {
		Offset int `xml:"Offset,attr"`
	} `xml:"IndexedPageFolderView"`
	Shape struct {
		MIME  string `xml:"IncludeMimeContent"`
		Props []struct {
			Field string `xml:"FieldURI,attr"`
		} `xml:"AdditionalProperties>FieldURI"`
	} `xml:"ItemShape"`
	ItemIds struct {
		IDs []idRef `xml:"ItemId"`
	} `xml:"ItemIds"`
	Changes []struct {
		ItemID  idRef `xml:"ItemId"`
		Updates struct {
			Set []struct {
				Field struct {
					URI string `xml:"FieldURI,attr"`
				} `xml:"FieldURI"`
				Ext struct {
					Tag string `xml:"PropertyTag,attr"`
				} `xml:"ExtendedFieldURI"`
				Inner []byte `xml:",innerxml"`
			} `xml:"SetItemField"`
			Del []struct {
				Ext struct {
					Tag string `xml:"PropertyTag,attr"`
				} `xml:"ExtendedFieldURI"`
			} `xml:"DeleteItemField"`
		} `xml:"Updates"`
	} `xml:"ItemChanges>ItemChange"`
	Items struct {
		Message []struct {
			MIME string `xml:"MimeContent"`
			Ext  []struct {
				Field struct {
					Tag string `xml:"PropertyTag,attr"`
				} `xml:"ExtendedFieldURI"`
				Value string `xml:"Value"`
			} `xml:"ExtendedProperty"`
			Bcc []struct {
				Email string `xml:"EmailAddress"`
			} `xml:"BccRecipients>Mailbox"`
		} `xml:"Message"`
	} `xml:"Items"`
	Folders struct {
		Folder []struct {
			Name string `xml:"DisplayName"`
		} `xml:"Folder"`
	} `xml:"Folders"`
}

func errMsg(op, code, text string) string {
	return `<m:` + op + `ResponseMessage ResponseClass="Error"><m:MessageText>` + esc(text) +
		`</m:MessageText><m:ResponseCode>` + code + `</m:ResponseCode></m:` + op + `ResponseMessage>`
}

func okMsg(op, inner string) string {
	return `<m:` + op + `ResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` + inner + `</m:` + op + `ResponseMessage>`
}

func (s *Server) dispatch(op string, attrs map[string]string, inner []byte) string {
	var b opBody
	_ = xml.Unmarshal(append(append([]byte("<x>"), inner...), "</x>"...), &b)
	switch op {
	case "GetFolder":
		var out strings.Builder
		refs := append(append([]idRef(nil), b.FolderIds.Dist...), b.FolderIds.IDs...)
		for _, r := range refs {
			f := s.folders[s.resolve(r.ID)]
			if f == nil {
				out.WriteString(errMsg(op, "ErrorFolderNotFound", "нет папки"))
				continue
			}
			out.WriteString(okMsg(op, `<m:Folders>`+s.folderXML(f)+`</m:Folders>`))
		}
		return out.String()
	case "FindFolder":
		root := s.resolve(b.ParentFolderIds.first())
		var all []*Folder
		var walk func(string)
		walk = func(parent string) {
			var kids []*Folder
			for _, f := range s.folders {
				if f.Parent == parent {
					kids = append(kids, f)
				}
			}
			sort.Slice(kids, func(i, j int) bool { return kids[i].ID < kids[j].ID })
			for _, f := range kids {
				all = append(all, f)
				walk(f.ID)
			}
		}
		walk(root)
		var fx strings.Builder
		for _, f := range all {
			fx.WriteString(s.folderXML(f))
		}
		return okMsg(op, `<m:RootFolder IndexedPagingOffset="`+strconv.Itoa(len(all))+`" TotalItemsInView="`+strconv.Itoa(len(all))+
			`" IncludesLastItemInRange="true"><t:Folders>`+fx.String()+`</t:Folders></m:RootFolder>`)
	case "SyncFolderItems":
		return s.syncItems(op, b)
	case "GetItem":
		for _, prop := range b.Shape.Props {
			if prop.Field == "message:InReplyTo" {
				return errMsg(op, "ErrorInvalidRequest", "The request is invalid.")
			}
		}
		var out strings.Builder
		mime := strings.EqualFold(b.Shape.MIME, "true")
		for _, r := range b.ItemIds.IDs {
			it := s.items[r.ID]
			if it == nil || it.Deleted {
				out.WriteString(errMsg(op, "ErrorItemNotFound", "нет письма"))
				continue
			}
			out.WriteString(okMsg(op, `<m:Items>`+s.itemXML(it, mime)+`</m:Items>`))
		}
		return out.String()
	case "UpdateItem":
		var out strings.Builder
		for _, ch := range b.Changes {
			it := s.items[ch.ItemID.ID]
			if it == nil || it.Deleted {
				out.WriteString(errMsg(op, "ErrorItemNotFound", "нет письма"))
				continue
			}
			for _, set := range ch.Updates.Set {
				switch {
				case set.Field.URI == "message:IsRead":
					it.Read = bytes.Contains(set.Inner, []byte(">true<"))
				case strings.EqualFold(set.Ext.Tag, "0x1090"):
					it.Flagged = bytes.Contains(set.Inner, []byte(">2<"))
					it.Version++
				}
			}
			for _, del := range ch.Updates.Del {
				if strings.EqualFold(del.Ext.Tag, "0x1090") {
					it.Flagged = false
					it.Version++
				}
			}
			out.WriteString(okMsg(op, `<m:Items><t:Message><t:ItemId Id="`+it.ID+`"/></t:Message></m:Items>`))
		}
		return out.String()
	case "MoveItem", "CopyItem":
		to := s.resolve(b.ToFolderId.first())
		var out strings.Builder
		for _, r := range b.ItemIds.IDs {
			it := s.items[r.ID]
			if it == nil || it.Deleted || s.folders[to] == nil {
				out.WriteString(errMsg(op, "ErrorItemNotFound", "нет письма"))
				continue
			}
			var nid string
			if op == "MoveItem" {
				nid = s.move(r.ID, to)
			} else {
				nid = s.id("I")
				c := *it
				c.ID, c.Folder, c.Version = nid, to, 1
				s.items[nid] = &c
			}
			out.WriteString(okMsg(op, `<m:Items><t:Message><t:ItemId Id="`+nid+`"/></t:Message></m:Items>`))
		}
		return out.String()
	case "DeleteItem":
		var out strings.Builder
		for _, r := range b.ItemIds.IDs {
			it := s.items[r.ID]
			if it == nil || it.Deleted {
				out.WriteString(errMsg(op, "ErrorItemNotFound", "нет письма"))
				continue
			}
			if attrs["DeleteType"] != "SoftDelete" {
				out.WriteString(errMsg(op, "ErrorInvalidRequest", "поддельный сервер принимает только SoftDelete"))
				continue
			}
			it.Deleted = true
			out.WriteString(okMsg(op, ""))
		}
		return out.String()
	case "CreateItem":
		var out strings.Builder
		for _, m := range b.Items.Message {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.MIME))
			if err != nil {
				out.WriteString(errMsg(op, "ErrorInvalidRequest", "MIME не base64"))
				continue
			}
			if attrs["MessageDisposition"] == "SendAndSaveCopy" {
				s.sent = append(s.sent, raw)
				var bcc []string
				for _, b := range m.Bcc {
					bcc = append(bcc, b.Email)
				}
				s.sentBcc = append(s.sentBcc, bcc)
			}
			flags := -1
			for _, e := range m.Ext {
				if strings.EqualFold(e.Field.Tag, "0x0E07") {
					flags, _ = strconv.Atoi(strings.TrimSpace(e.Value))
				}
			}
			id := s.id("I")
			s.items[id] = &Item{ID: id, Folder: s.resolve(b.SavedFolder.first()), MIME: raw, Received: time.Now(),
				Read: flags == 1, Draft: flags < 0, Version: 1}
			out.WriteString(okMsg(op, `<m:Items><t:Message><t:ItemId Id="`+id+`"/></t:Message></m:Items>`))
		}
		return out.String()
	case "CreateFolder":
		parent := s.resolve(b.ParentFolderId.first())
		if len(b.Folders.Folder) == 0 || s.folders[parent] == nil {
			return errMsg(op, "ErrorFolderNotFound", "нет родительской папки")
		}
		id := s.addFolder(parent, b.Folders.Folder[0].Name, "IPF.Note", "")
		return okMsg(op, `<m:Folders><t:Folder><t:FolderId Id="`+id+`"/></t:Folder></m:Folders>`)
	}
	return errMsg(op, "ErrorInvalidRequest", "поддельный сервер не знает "+op)
}

func (s *Server) folderXML(f *Folder) string {
	total, unread := 0, 0
	for _, it := range s.items {
		if it.Folder == f.ID && !it.Deleted {
			total++
			if !it.Read {
				unread++
			}
		}
	}
	return `<t:Folder><t:FolderId Id="` + f.ID + `"/><t:ParentFolderId Id="` + f.Parent + `"/><t:FolderClass>` + f.Class +
		`</t:FolderClass><t:DisplayName>` + esc(f.Name) + `</t:DisplayName><t:TotalCount>` + strconv.Itoa(total) +
		`</t:TotalCount><t:UnreadCount>` + strconv.Itoa(unread) + `</t:UnreadCount></t:Folder>`
}

func (s *Server) syncItems(op string, b opBody) string {
	folder := s.resolve(b.SyncFolderId.first())
	if s.folders[folder] == nil {
		return errMsg(op, "ErrorSyncFolderNotFound", "нет папки")
	}
	withMsgID := false
	for _, p := range b.Shape.Props {
		if p.Field == "message:InternetMessageId" {
			withMsgID = true
		}
	}
	if withMsgID && s.RejectMessageIDInSync {
		return errMsg(op, "ErrorInvalidPropertyRequest", "свойство InternetMessageId здесь не отдаётся")
	}
	old := map[string]itemMark{}
	if b.SyncState != "" {
		st, ok := s.states[b.SyncState]
		if !ok {
			return errMsg(op, "ErrorInvalidSyncStateData", "состояние устарело")
		}
		old = st
	}
	type change struct {
		kind string
		it   Item
		id   string
	}
	var changes []change
	cur := s.inFolder(folder)
	seen := map[string]bool{}
	for _, it := range cur {
		seen[it.ID] = true
		m, ok := old[it.ID]
		switch {
		case !ok:
			changes = append(changes, change{kind: "Create", it: it})
		case m.version != it.Version:
			changes = append(changes, change{kind: "Update", it: it})
		case m.read != it.Read:
			changes = append(changes, change{kind: "ReadFlagChange", it: it})
		}
	}
	var gone []string
	for id := range old {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	sort.Strings(gone)
	for _, id := range gone {
		changes = append(changes, change{kind: "Delete", id: id})
	}
	page := s.PageSize
	if page <= 0 {
		page = 512
	}
	last := len(changes) <= page
	if !last {
		changes = changes[:page]
	}
	next := map[string]itemMark{}
	for k, v := range old {
		next[k] = v
	}
	var cx strings.Builder
	for _, ch := range changes {
		switch ch.kind {
		case "Create", "Update":
			next[ch.it.ID] = itemMark{version: ch.it.Version, read: ch.it.Read}
			cx.WriteString(`<t:` + ch.kind + `>` + s.listXML(ch.it, withMsgID) + `</t:` + ch.kind + `>`)
		case "ReadFlagChange":
			next[ch.it.ID] = itemMark{version: ch.it.Version, read: ch.it.Read}
			cx.WriteString(`<t:ReadFlagChange><t:ItemId Id="` + ch.it.ID + `"/><t:IsRead>` + strconv.FormatBool(ch.it.Read) + `</t:IsRead></t:ReadFlagChange>`)
		case "Delete":
			delete(next, ch.id)
			cx.WriteString(`<t:Delete><t:ItemId Id="` + ch.id + `"/></t:Delete>`)
		}
	}
	token := s.id("S")
	s.states[token] = next
	return okMsg(op, `<m:SyncState>`+token+`</m:SyncState><m:IncludesLastItemInRange>`+strconv.FormatBool(last)+
		`</m:IncludesLastItemInRange><m:Changes>`+cx.String()+`</m:Changes>`)
}

func (s *Server) listXML(it Item, withMsgID bool) string {
	x := `<t:Message><t:ItemId Id="` + it.ID + `" ChangeKey="CK` + strconv.Itoa(it.Version) + `"/>` +
		`<t:DateTimeReceived>` + it.Received.UTC().Format(time.RFC3339) + `</t:DateTimeReceived>` +
		`<t:Size>` + strconv.Itoa(len(it.MIME)+300) + `</t:Size><t:IsDraft>` + strconv.FormatBool(it.Draft) + `</t:IsDraft>`
	if it.Flagged {
		x += `<t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x1090" PropertyType="Integer"/><t:Value>2</t:Value></t:ExtendedProperty>`
	}
	if withMsgID {
		if h := header(it.MIME); h.Get("Message-ID") != "" {
			x += `<t:InternetMessageId>` + esc(h.Get("Message-ID")) + `</t:InternetMessageId>`
		}
	}
	return x + `<t:IsRead>` + strconv.FormatBool(it.Read) + `</t:IsRead></t:Message>`
}

func (s *Server) itemXML(it *Item, mime bool) string {
	x := `<t:Message><t:ItemId Id="` + it.ID + `" ChangeKey="CK` + strconv.Itoa(it.Version) + `"/>`
	if mime {
		return x + `<t:MimeContent CharacterSet="UTF-8">` + base64.StdEncoding.EncodeToString(it.MIME) + `</t:MimeContent></t:Message>`
	}
	h := header(it.MIME)
	x += `<t:Subject>` + esc(h.Get("Subject")) + `</t:Subject>`
	if d, err := h.Date(); err == nil {
		x += `<t:DateTimeSent>` + d.UTC().Format(time.RFC3339) + `</t:DateTimeSent>`
	}
	x += `<t:DateTimeReceived>` + it.Received.UTC().Format(time.RFC3339) + `</t:DateTimeReceived>`
	for _, f := range []struct{ name, hdr string }{{"From", "From"}, {"ToRecipients", "To"}, {"CcRecipients", "Cc"}, {"ReplyTo", "Reply-To"}} {
		list, _ := h.AddressList(f.hdr)
		if len(list) == 0 {
			continue
		}
		x += `<t:` + f.name + `>`
		for _, a := range list {
			x += `<t:Mailbox><t:Name>` + esc(a.Name) + `</t:Name><t:EmailAddress>` + esc(a.Address) + `</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox>`
		}
		x += `</t:` + f.name + `>`
	}
	if v := h.Get("Message-ID"); v != "" {
		x += `<t:InternetMessageId>` + esc(v) + `</t:InternetMessageId>`
	}
	if v := h.Get("In-Reply-To"); v != "" {
		x += `<t:InReplyTo>` + esc(v) + `</t:InReplyTo>`
	}
	if v := h.Get("References"); v != "" {
		x += `<t:References>` + esc(v) + `</t:References>`
	}
	return x + `</t:Message>`
}

func header(raw []byte) mail.Header {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return mail.Header{}
	}
	return m.Header
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
