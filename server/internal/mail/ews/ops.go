package ews

// Операции EWS, которые нужны переходнику. Разбираем только нужные поля:
// чем меньше связей со схемой, тем меньше поломок на другой версии Exchange.

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Распределённые имена папок EWS.
const (
	FolderRoot    = "msgfolderroot"
	FolderInbox   = "inbox"
	FolderJunk    = "junkemail"
	FolderTrash   = "deleteditems"
	FolderSent    = "sentitems"
	FolderDrafts  = "drafts"
	FolderOutbox  = "outbox"
	FolderSync    = "syncissues"
	FolderConflic = "conflicts"
	FolderLocal   = "localfailures"
	FolderServer  = "serverfailures"
)

// Флаг письма — свойство PR_FLAG_STATUS (0x1090): 2 — помечено, 1 —
// выполнено. Свойство, а не поле item:Flag, потому что поле есть только у
// Exchange 2013 и новее, а свойство — у всех.
const flagTag = "0x1090"

// Флаги сообщения PR_MESSAGE_FLAGS (0x0E07): ставятся только при создании.
// 1 — прочитано и не черновик: так выглядит копия отправленного.
const messageFlagsTag = "0x0E07"

// Folder — папка Exchange.
type Folder struct {
	ID       string
	ParentID string
	Name     string
	Class    string
	Total    int
	Unread   int
}

// Address — адрес из свойства письма. Routing "EX" значит, что вместо
// почтового адреса Exchange отдал свой внутренний (legacyExchangeDN).
type Address struct {
	Name    string
	Email   string
	Routing string
}

// ItemData — письмо целиком или его свойства, как их отдал GetItem.
type ItemData struct {
	ID         string
	Kind       string
	MIME       []byte
	Subject    string
	Sent       time.Time
	Received   time.Time
	MessageID  string
	InReplyTo  string
	References string
	From       []Address
	Sender     []Address
	To         []Address
	Cc         []Address
	Bcc        []Address
	ReplyTo    []Address
	Size       int64
}

// SyncPage — одна порция изменений папки.
type SyncPage struct {
	State   string
	Last    bool
	Created []Item
	Updated []Item
	Deleted []string
	Read    map[string]bool
}

// ---- ответ ----

type envelope struct {
	Body struct {
		Fault *soapFault `xml:"Fault"`
		Resp  struct {
			Class       string         `xml:"ResponseClass,attr"`
			PhotoCode   string         `xml:"ResponseCode"`
			PictureData string         `xml:"PictureData"`
			Busy        []busyResponse `xml:"FreeBusyResponseArray>FreeBusyResponse"`
			Messages    struct {
				List []respMsg `xml:",any"`
			} `xml:"ResponseMessages"`
		} `xml:",any"`
	} `xml:"Body"`
}

type soapFault struct {
	String string `xml:"faultstring"`
	Detail struct {
		Code    string `xml:"ResponseCode"`
		Message string `xml:"Message"`
	} `xml:"detail"`
}

type respMsg struct {
	Resolutions    []resolution    `xml:"ResolutionSet>Resolution"`
	Attachments    deskAttachments `xml:"Attachments"`
	SubscriptionID string          `xml:"SubscriptionId"`
	XMLName        xml.Name
	Class          string     `xml:"ResponseClass,attr"`
	Code           string     `xml:"ResponseCode"`
	Text           string     `xml:"MessageText"`
	Folders        folderList `xml:"Folders"`
	RootFolder     struct {
		Offset       int           `xml:"IndexedPagingOffset,attr"`
		Last         string        `xml:"IncludesLastItemInRange,attr"`
		Appointments []Appointment `xml:"Items>CalendarItem"`
		Folders      folderList    `xml:"Folders"`
	} `xml:"RootFolder"`
	Items     itemList   `xml:"Items"`
	SyncState string     `xml:"SyncState"`
	Last      string     `xml:"IncludesLastItemInRange"`
	Changes   changeList `xml:"Changes"`
}

func (m respMsg) err() error {
	if m.Class == "" || m.Class == "Success" || m.Class == "Warning" {
		return nil
	}
	return &ResponseError{Code: strings.TrimSpace(m.Code), Text: strings.TrimSpace(m.Text)}
}

type folderList struct {
	List []rawFolder `xml:",any"`
}

type rawFolder struct {
	XMLName  xml.Name
	ID       idAttr `xml:"FolderId"`
	Parent   idAttr `xml:"ParentFolderId"`
	Class    string `xml:"FolderClass"`
	Name     string `xml:"DisplayName"`
	Total    int    `xml:"TotalCount"`
	Unread   int    `xml:"UnreadCount"`
	Children int    `xml:"ChildFolderCount"`
}

func (f rawFolder) folder() Folder {
	return Folder{ID: f.ID.ID, ParentID: f.Parent.ID, Name: f.Name, Class: f.Class, Total: f.Total, Unread: f.Unread}
}

type idAttr struct {
	ID        string `xml:"Id,attr"`
	ChangeKey string `xml:"ChangeKey,attr"`
}

type itemList struct {
	List []rawItem `xml:",any"`
}

type changeList struct {
	List []rawChange `xml:",any"`
}

type rawChange struct {
	XMLName xml.Name
	ItemID  idAttr    `xml:"ItemId"`
	IsRead  string    `xml:"IsRead"`
	Items   []rawItem `xml:",any"`
}

type rawItem struct {
	AllowNewTimeProposal *bool `xml:"AllowNewTimeProposal"`

	Organizer         mailboxList     `xml:"Organizer"`
	Required          []mailboxList   `xml:"RequiredAttendees>Attendee"`
	Optional          []mailboxList   `xml:"OptionalAttendees>Attendee"`
	ProposeNewTime    *struct{}       `xml:"ResponseObjects>ProposeNewTime"`
	CalendarStart     time.Time       `xml:"Start"`
	CalendarEnd       time.Time       `xml:"End"`
	CalendarKind      string          `xml:"CalendarItemType"`
	CalendarResponse  string          `xml:"MyResponseType"`
	CalendarAllDay    bool            `xml:"IsAllDayEvent"`
	CalendarMeeting   bool            `xml:"IsMeeting"`
	CalendarCancelled bool            `xml:"IsCancelled"`
	CalendarUID       string          `xml:"UID"`
	Body              DeskBody        `xml:"Body"`
	Attachments       deskAttachments `xml:"Attachments"`
	XMLName           xml.Name
	ID                idAttr      `xml:"ItemId"`
	MIME              string      `xml:"MimeContent"`
	Subject           string      `xml:"Subject"`
	Received          string      `xml:"DateTimeReceived"`
	Sent              string      `xml:"DateTimeSent"`
	Size              int64       `xml:"Size"`
	IsDraft           string      `xml:"IsDraft"`
	IsRead            string      `xml:"IsRead"`
	MessageID         string      `xml:"InternetMessageId"`
	InReplyTo         string      `xml:"InReplyTo"`
	References        string      `xml:"References"`
	From              mailboxList `xml:"From"`
	Sender            mailboxList `xml:"Sender"`
	To                mailboxList `xml:"ToRecipients"`
	Cc                mailboxList `xml:"CcRecipients"`
	Bcc               mailboxList `xml:"BccRecipients"`
	ReplyTo           mailboxList `xml:"ReplyTo"`
	Extended          []struct {
		Field struct {
			Tag string `xml:"PropertyTag,attr"`
		} `xml:"ExtendedFieldURI"`
		Value string `xml:"Value"`
	} `xml:"ExtendedProperty"`
}

type mailboxList struct {
	Response string `xml:"ResponseType"`
	List     []struct {
		Name    string `xml:"Name"`
		Email   string `xml:"EmailAddress"`
		Routing string `xml:"RoutingType"`
	} `xml:"Mailbox"`
}

func (l mailboxList) addresses() []Address {
	var out []Address
	for _, m := range l.List {
		out = append(out, Address{Name: strings.TrimSpace(m.Name), Email: strings.TrimSpace(m.Email), Routing: strings.ToUpper(strings.TrimSpace(m.Routing))})
	}
	return out
}

func (it rawItem) ext(tag string) (string, bool) {
	for _, p := range it.Extended {
		if sameTag(p.Field.Tag, tag) {
			return strings.TrimSpace(p.Value), true
		}
	}
	return "", false
}

func sameTag(a, b string) bool {
	x, err1 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(a), "0x"), 16, 32)
	y, err2 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(b), "0x"), 16, 32)
	return err1 == nil && err2 == nil && x == y
}

// item — строка списка папки из свойств, что пришли в SyncFolderItems.
func (it rawItem) item() Item {
	out := Item{
		ID:        it.ID.ID,
		Kind:      it.XMLName.Local,
		Received:  parseTime(it.Received),
		Read:      isTrue(it.IsRead),
		Draft:     isTrue(it.IsDraft),
		MessageID: strings.TrimSpace(it.MessageID),
		Size:      it.Size,
	}
	if v, ok := it.ext(flagTag); ok && v == "2" {
		out.Flagged = true
	}
	return out
}

func (it rawItem) data() (ItemData, error) {
	d := ItemData{
		ID:         it.ID.ID,
		Kind:       it.XMLName.Local,
		Subject:    it.Subject,
		Sent:       parseTime(it.Sent),
		Received:   parseTime(it.Received),
		MessageID:  strings.TrimSpace(it.MessageID),
		InReplyTo:  strings.TrimSpace(it.InReplyTo),
		References: strings.TrimSpace(it.References),
		From:       it.From.addresses(),
		Sender:     it.Sender.addresses(),
		To:         it.To.addresses(),
		Cc:         it.Cc.addresses(),
		Bcc:        it.Bcc.addresses(),
		ReplyTo:    it.ReplyTo.addresses(),
		Size:       it.Size,
	}
	if s := strings.TrimSpace(it.MIME); s != "" {
		raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err != nil {
			return d, fmt.Errorf("письмо %s: MIME не раскодировался: %w", short(it.ID.ID), err)
		}
		d.MIME = raw
	}
	return d, nil
}

func isTrue(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "true") }

func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

// short — начало длинного ItemId для ошибок: целиком он нечитаем.
func short(id string) string {
	if len(id) > 12 {
		return id[len(id)-12:]
	}
	return id
}

func folderIDXML(id string) string {
	if isDistinguished(id) {
		return `<t:DistinguishedFolderId Id="` + esc(id) + `"/>`
	}
	return `<t:FolderId Id="` + esc(id) + `"/>`
}

func isDistinguished(id string) bool {
	switch id {
	case FolderRoot, FolderInbox, FolderJunk, FolderTrash, FolderSent, FolderDrafts, FolderOutbox,
		FolderSync, FolderConflic, FolderLocal, FolderServer:
		return true
	}
	return false
}

func itemIDsXML(ids []string) string {
	var b strings.Builder
	for _, id := range ids {
		b.WriteString(`<t:ItemId Id="`)
		b.WriteString(esc(id))
		b.WriteString(`"/>`)
	}
	return b.String()
}

// ---- операции ----

const folderProps = `<m:FolderShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
	`<t:FieldURI FieldURI="folder:DisplayName"/><t:FieldURI FieldURI="folder:ParentFolderId"/>` +
	`<t:FieldURI FieldURI="folder:FolderClass"/><t:FieldURI FieldURI="folder:TotalCount"/>` +
	`<t:FieldURI FieldURI="folder:UnreadCount"/></t:AdditionalProperties></m:FolderShape>`

// GetFolders — папки по распределённым именам или id. Папки, которых у
// сервера нет (у старых версий нет части распределённых), в ответ не
// попадают и ошибкой не считаются.
func (c *Client) GetFolders(ctx context.Context, ids ...string) (map[string]Folder, error) {
	var b strings.Builder
	b.WriteString(`<m:GetFolder>` + folderProps + `<m:FolderIds>`)
	for _, id := range ids {
		b.WriteString(folderIDXML(id))
	}
	b.WriteString(`</m:FolderIds></m:GetFolder>`)
	var env envelope
	if err := c.call(ctx, b.String(), &env); err != nil {
		return nil, err
	}
	out := map[string]Folder{}
	msgs := env.Body.Resp.Messages.List
	for i, m := range msgs {
		if i >= len(ids) {
			break
		}
		if err := m.err(); err != nil {
			if IsCode(err, "ErrorFolderNotFound") || IsCode(err, "ErrorInvalidDistinguishedFolderId") ||
				IsCode(err, "ErrorInvalidIdMalformed") || IsCode(err, "ErrorInvalidRequest") {
				continue
			}
			return nil, err
		}
		if len(m.Folders.List) > 0 {
			out[ids[i]] = m.Folders.List[0].folder()
		}
	}
	return out, nil
}

// FindFolders — все папки под корнем почтовых папок, вглубь, страницами.
func (c *Client) FindFolders(ctx context.Context) ([]Folder, error) {
	var out []Folder
	offset := 0
	for page := 0; page < 50; page++ {
		body := `<m:FindFolder Traversal="Deep">` + folderProps +
			`<m:IndexedPageFolderView MaxEntriesReturned="500" Offset="` + strconv.Itoa(offset) + `" BasePoint="Beginning"/>` +
			`<m:ParentFolderIds>` + folderIDXML(FolderRoot) + `</m:ParentFolderIds></m:FindFolder>`
		var env envelope
		if err := c.call(ctx, body, &env); err != nil {
			return nil, err
		}
		msgs := env.Body.Resp.Messages.List
		if len(msgs) == 0 {
			return nil, fmt.Errorf("Exchange не прислал список папок")
		}
		if err := msgs[0].err(); err != nil {
			return nil, err
		}
		got := msgs[0].RootFolder.Folders.List
		for _, f := range got {
			out = append(out, f.folder())
		}
		if isTrue(msgs[0].RootFolder.Last) || len(got) == 0 {
			return out, nil
		}
		offset += len(got)
	}
	return out, nil
}

// syncProps — свойства письма для списка папки: всё, по чему переходник
// ищет и что показывает флагами, без тела.
func syncProps(withMessageID bool) string {
	s := `<m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
		`<t:FieldURI FieldURI="item:DateTimeReceived"/><t:FieldURI FieldURI="item:Size"/>` +
		`<t:FieldURI FieldURI="item:IsDraft"/><t:FieldURI FieldURI="message:IsRead"/>`
	if withMessageID {
		s += `<t:FieldURI FieldURI="message:InternetMessageId"/>`
	}
	return s + `<t:ExtendedFieldURI PropertyTag="` + flagTag + `" PropertyType="Integer"/></t:AdditionalProperties></m:ItemShape>`
}

// SyncItems — изменения папки после состояния state (пусто — с начала).
// withMessageID=false — запасной путь для сервера, который не отдаёт
// Message-ID в этом запросе: тогда его спросят у GetItem.
func (c *Client) SyncItems(ctx context.Context, folderID, state string, withMessageID bool) (SyncPage, error) {
	body := `<m:SyncFolderItems>` + syncProps(withMessageID) +
		`<m:SyncFolderId>` + folderIDXML(folderID) + `</m:SyncFolderId>`
	if state != "" {
		body += `<m:SyncState>` + esc(state) + `</m:SyncState>`
	}
	body += `<m:MaxChangesReturned>512</m:MaxChangesReturned><m:SyncScope>NormalItems</m:SyncScope></m:SyncFolderItems>`
	var env envelope
	if err := c.call(ctx, body, &env); err != nil {
		return SyncPage{}, err
	}
	msgs := env.Body.Resp.Messages.List
	if len(msgs) == 0 {
		return SyncPage{}, fmt.Errorf("Exchange не прислал изменения папки")
	}
	if err := msgs[0].err(); err != nil {
		return SyncPage{}, err
	}
	m := msgs[0]
	p := SyncPage{State: m.SyncState, Last: isTrue(m.Last), Read: map[string]bool{}}
	for _, ch := range m.Changes.List {
		switch ch.XMLName.Local {
		case "Create", "Update":
			for _, it := range ch.Items {
				if it.ID.ID == "" {
					continue
				}
				if ch.XMLName.Local == "Create" {
					p.Created = append(p.Created, it.item())
				} else {
					p.Updated = append(p.Updated, it.item())
				}
			}
		case "Delete":
			if ch.ItemID.ID != "" {
				p.Deleted = append(p.Deleted, ch.ItemID.ID)
			}
		case "ReadFlagChange":
			if ch.ItemID.ID != "" {
				p.Read[ch.ItemID.ID] = isTrue(ch.IsRead)
			}
		}
	}
	return p, nil
}

const envelopeProps = `<t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:DateTimeSent"/>` +
	`<t:FieldURI FieldURI="item:DateTimeReceived"/><t:FieldURI FieldURI="item:Size"/>` +
	`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:Sender"/>` +
	`<t:FieldURI FieldURI="message:ToRecipients"/><t:FieldURI FieldURI="message:CcRecipients"/>` +
	`<t:FieldURI FieldURI="message:BccRecipients"/><t:FieldURI FieldURI="message:ReplyTo"/>` +
	`<t:FieldURI FieldURI="message:InternetMessageId"/><t:FieldURI FieldURI="item:InReplyTo"/>` +
	`<t:FieldURI FieldURI="message:References"/>`

// GetItems — письма по id: свойства конверта или MIME целиком. Письма,
// которых уже нет, в ответ не попадают.
func (c *Client) GetItems(ctx context.Context, ids []string, mime bool) (map[string]ItemData, error) {
	out := map[string]ItemData{}
	batch := 50
	if mime {
		batch = 5 // MIME вместе с вложениями: держим ответ небольшим
	}
	for start := 0; start < len(ids); start += batch {
		part := ids[start:min(start+batch, len(ids))]
		shape := `<m:ItemShape><t:BaseShape>IdOnly</t:BaseShape>`
		if mime {
			shape += `<t:IncludeMimeContent>true</t:IncludeMimeContent>`
		} else {
			shape += `<t:AdditionalProperties>` + envelopeProps + `</t:AdditionalProperties>`
		}
		shape += `</m:ItemShape>`
		var env envelope
		if err := c.call(ctx, `<m:GetItem>`+shape+`<m:ItemIds>`+itemIDsXML(part)+`</m:ItemIds></m:GetItem>`, &env); err != nil {
			return out, err
		}
		for _, m := range env.Body.Resp.Messages.List {
			if err := m.err(); err != nil {
				if IsCode(err, "ErrorItemNotFound") {
					continue
				}
				return out, err
			}
			for _, it := range m.Items.List {
				d, err := it.data()
				if err != nil {
					return out, err
				}
				out[d.ID] = d
			}
		}
	}
	return out, nil
}

// Ref — письмо и его вид (Message, MeetingRequest, …): поле прочитанности
// пишется внутри элемента того же вида, что у письма.
type Ref struct {
	ID   string
	Kind string
}

// SetRead — пометить прочитанным или непрочитанным.
func (c *Client) SetRead(ctx context.Context, refs []Ref, read bool) error {
	return c.update(ctx, refs, func(r Ref) string {
		return `<t:SetItemField><t:FieldURI FieldURI="message:IsRead"/><t:` + kindOf(r) + `><t:IsRead>` +
			strconv.FormatBool(read) + `</t:IsRead></t:` + kindOf(r) + `></t:SetItemField>`
	})
}

// SetFlag — поставить или снять флаг письма.
func (c *Client) SetFlag(ctx context.Context, refs []Ref, on bool) error {
	field := `<t:ExtendedFieldURI PropertyTag="` + flagTag + `" PropertyType="Integer"/>`
	return c.update(ctx, refs, func(r Ref) string {
		if !on {
			return `<t:DeleteItemField>` + field + `</t:DeleteItemField>`
		}
		return `<t:SetItemField>` + field + `<t:` + kindOf(r) + `><t:ExtendedProperty>` + field +
			`<t:Value>2</t:Value></t:ExtendedProperty></t:` + kindOf(r) + `></t:SetItemField>`
	})
}

func kindOf(r Ref) string {
	switch r.Kind {
	case "Message", "MeetingRequest", "MeetingResponse", "MeetingCancellation", "MeetingMessage":
		return r.Kind
	}
	return "Message"
}

func (c *Client) update(ctx context.Context, refs []Ref, change func(Ref) string) error {
	for start := 0; start < len(refs); start += 50 {
		part := refs[start:min(start+50, len(refs))]
		var b strings.Builder
		b.WriteString(`<m:UpdateItem MessageDisposition="SaveOnly" ConflictResolution="AlwaysOverwrite" SuppressReadReceipts="true"><m:ItemChanges>`)
		for _, r := range part {
			b.WriteString(`<t:ItemChange><t:ItemId Id="` + esc(r.ID) + `"/><t:Updates>` + change(r) + `</t:Updates></t:ItemChange>`)
		}
		b.WriteString(`</m:ItemChanges></m:UpdateItem>`)
		var env envelope
		if err := c.call(ctx, b.String(), &env); err != nil {
			return err
		}
		if err := firstErr(env, "ErrorItemNotFound"); err != nil {
			return err
		}
	}
	return nil
}

// firstErr — первая ошибка ответа, кроме перечисленных кодов.
func firstErr(env envelope, skip ...string) error {
	for _, m := range env.Body.Resp.Messages.List {
		err := m.err()
		if err == nil {
			continue
		}
		ok := false
		for _, code := range skip {
			if IsCode(err, code) {
				ok = true
			}
		}
		if !ok {
			return err
		}
	}
	return nil
}

// Move переносит письма в папку и возвращает их новые id в том же
// порядке (пусто, если сервер нового id не назвал).
func (c *Client) Move(ctx context.Context, ids []string, folderID string) ([]string, error) {
	return c.moveCopy(ctx, "MoveItem", ids, folderID)
}

// Copy копирует письма в папку.
func (c *Client) Copy(ctx context.Context, ids []string, folderID string) ([]string, error) {
	return c.moveCopy(ctx, "CopyItem", ids, folderID)
}

func (c *Client) moveCopy(ctx context.Context, op string, ids []string, folderID string) ([]string, error) {
	var out []string
	for start := 0; start < len(ids); start += 50 {
		part := ids[start:min(start+50, len(ids))]
		body := `<m:` + op + `><m:ToFolderId>` + folderIDXML(folderID) + `</m:ToFolderId><m:ItemIds>` +
			itemIDsXML(part) + `</m:ItemIds><m:ReturnNewItemIds>true</m:ReturnNewItemIds></m:` + op + `>`
		var env envelope
		if err := c.call(ctx, body, &env); err != nil {
			return out, err
		}
		msgs := env.Body.Resp.Messages.List
		for i := range part {
			id := ""
			if i < len(msgs) {
				if err := msgs[i].err(); err != nil {
					if !IsCode(err, "ErrorItemNotFound") {
						return out, err
					}
				} else if len(msgs[i].Items.List) > 0 {
					id = msgs[i].Items.List[0].ID.ID
				}
			}
			out = append(out, id)
		}
	}
	return out, nil
}

// Delete — мягкое удаление: письмо уходит из папки, но остаётся среди
// восстановимых удалённых. Копия в архиве Сёмы остаётся в любом случае.
func (c *Client) Delete(ctx context.Context, ids []string) error {
	for start := 0; start < len(ids); start += 50 {
		part := ids[start:min(start+50, len(ids))]
		body := `<m:DeleteItem DeleteType="SoftDelete" SendMeetingCancellations="SendToNone" AffectedTaskOccurrences="AllOccurrences"><m:ItemIds>` +
			itemIDsXML(part) + `</m:ItemIds></m:DeleteItem>`
		var env envelope
		if err := c.call(ctx, body, &env); err != nil {
			return err
		}
		if err := firstErr(env, "ErrorItemNotFound"); err != nil {
			return err
		}
	}
	return nil
}

// CreateMIME кладёт письмо в папку как есть. read: письмо прочитано и не
// черновик (копия отправленного); draft: черновик. Возвращает id письма,
// если сервер его назвал.
func (c *Client) CreateMIME(ctx context.Context, folderID string, mime []byte, read, draft bool) (string, error) {
	item := `<t:Message><t:MimeContent CharacterSet="UTF-8">` + base64.StdEncoding.EncodeToString(mime) + `</t:MimeContent>`
	if !draft {
		flags := "0"
		if read {
			flags = "1"
		}
		item += `<t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="` + messageFlagsTag +
			`" PropertyType="Integer"/><t:Value>` + flags + `</t:Value></t:ExtendedProperty>`
	}
	item += `</t:Message>`
	body := `<m:CreateItem MessageDisposition="SaveOnly"><m:SavedItemFolderId>` + folderIDXML(folderID) +
		`</m:SavedItemFolderId><m:Items>` + item + `</m:Items></m:CreateItem>`
	var env envelope
	if err := c.call(ctx, body, &env); err != nil {
		return "", err
	}
	msgs := env.Body.Resp.Messages.List
	if len(msgs) == 0 {
		return "", fmt.Errorf("Exchange не подтвердил, что письмо сохранено")
	}
	if err := msgs[0].err(); err != nil {
		return "", err
	}
	if len(msgs[0].Items.List) > 0 {
		return msgs[0].Items.List[0].ID.ID, nil
	}
	return "", nil
}

// SendMIME отправляет письмо и кладёт копию в «Отправленные». bcc — адреса
// конверта, которых нет в заголовках письма: скрытые получатели.
func (c *Client) SendMIME(ctx context.Context, mime []byte, bcc []string) error {
	item := `<t:Message><t:MimeContent CharacterSet="UTF-8">` + base64.StdEncoding.EncodeToString(mime) + `</t:MimeContent>`
	if len(bcc) > 0 {
		item += `<t:BccRecipients>`
		for _, a := range bcc {
			item += `<t:Mailbox><t:EmailAddress>` + esc(a) + `</t:EmailAddress></t:Mailbox>`
		}
		item += `</t:BccRecipients>`
	}
	item += `</t:Message>`
	body := `<m:CreateItem MessageDisposition="SendAndSaveCopy"><m:SavedItemFolderId>` + folderIDXML(FolderSent) +
		`</m:SavedItemFolderId><m:Items>` + item + `</m:Items></m:CreateItem>`
	var env envelope
	if err := c.call(ctx, body, &env); err != nil {
		return err
	}
	msgs := env.Body.Resp.Messages.List
	if len(msgs) == 0 {
		return fmt.Errorf("Exchange не подтвердил отправку")
	}
	return msgs[0].err()
}

// CreateFolder заводит папку писем под parent.
func (c *Client) CreateFolder(ctx context.Context, parentID, name string) (string, error) {
	body := `<m:CreateFolder><m:ParentFolderId>` + folderIDXML(parentID) + `</m:ParentFolderId><m:Folders><t:Folder>` +
		`<t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>` + esc(name) + `</t:DisplayName></t:Folder></m:Folders></m:CreateFolder>`
	var env envelope
	if err := c.call(ctx, body, &env); err != nil {
		return "", err
	}
	msgs := env.Body.Resp.Messages.List
	if len(msgs) == 0 {
		return "", fmt.Errorf("Exchange не подтвердил, что папка заведена")
	}
	if err := msgs[0].err(); err != nil {
		return "", err
	}
	if len(msgs[0].Folders.List) > 0 {
		return msgs[0].Folders.List[0].ID.ID, nil
	}
	return "", nil
}

// sortItems — по дате получения, при равенстве по id: так новые письма
// получают номера в порядке прихода.
func sortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].Received.Equal(items[j].Received) {
			return items[i].Received.Before(items[j].Received)
		}
		return items[i].ID < items[j].ID
	})
}
