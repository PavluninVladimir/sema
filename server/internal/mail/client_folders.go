package mail

import (
	"fmt"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

type FolderEntry struct {
	Fetched
	Seen, Starred bool
	ExchangeID    string `json:"-"`
}

type FolderMessage struct {
	FolderEntry
	Body         RichBody
	Files        []*Attachment
	FileNames    []string
	Parts        []DeskPart        `json:"-"`
	Pictures     map[string]string `json:"-"`
	SecurityNote string            `json:"-"`
}

func (s *Session) FolderEntries(folder string, limit int) (uint32, []FolderEntry, error) {
	page, err := s.FolderPage(folder, limit, 0, 0)
	return page.Validity, page.Entries, err
}

type HeaderPage struct {
	Validity, Total, Next uint32
	Entries               []FolderEntry
}

// The anchor is a UID in this folder generation, never a message offset.
// An arrival after the first page must not shift the next batch.
func (s *Session) FolderPage(folder string, limit int, validity, before uint32) (HeaderPage, error) {
	selected, err := s.c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return HeaderPage{}, err
	}
	page := HeaderPage{Validity: selected.UIDValidity, Total: selected.NumMessages}
	if limit <= 0 || before != 0 && (validity == 0 || validity != page.Validity) {
		return HeaderPage{}, fmt.Errorf("папка обновилась, откройте список писем заново")
	}
	end := page.Total
	if before != 0 && end != 0 {
		end, err = s.beforeSequence(before, end)
		if err != nil {
			return HeaderPage{}, err
		}
	}
	if end == 0 {
		return page, nil
	}
	start := end - uint32(min(int(end), limit)) + 1
	set := imap.SeqSet{{Start: start, Stop: end}}
	rows, err := s.c.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true, Flags: true}).Collect()
	if err != nil {
		return HeaderPage{}, err
	}
	for _, row := range rows {
		if row.UID == 0 || row.SeqNum < start || row.SeqNum > end || (before != 0 && uint32(row.UID) >= before) {
			continue
		}
		page.Entries = append(page.Entries, folderEntry(row))
	}
	sort.Slice(page.Entries, func(i, j int) bool { return page.Entries[i].UID > page.Entries[j].UID })
	if len(page.Entries) == 0 {
		return HeaderPage{}, fmt.Errorf("список писем изменился, обновите папку")
	}
	if start > 1 {
		page.Next = page.Entries[len(page.Entries)-1].UID
	}
	return page, nil
}

func (s *Session) beforeSequence(before, total uint32) (uint32, error) {
	opt := &imap.FetchOptions{UID: true}
	rows, err := s.c.Fetch(imap.UIDSetNum(imap.UID(before)), opt).Collect()
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if uint32(r.UID) == before && r.SeqNum > 0 {
			return r.SeqNum - 1, nil
		}
	}
	// The message at the boundary may have been removed. Find its insertion
	// point with UID-only probes rather than downloading the whole mailbox.
	lo, hi := uint32(0), total
	for lo < hi {
		mid := hi - (hi-lo)/2
		rows, err = s.c.Fetch(imap.SeqSetNum(mid), opt).Collect()
		if err != nil {
			return 0, err
		}
		var uid uint32
		for _, row := range rows {
			if row.SeqNum == mid {
				uid = uint32(row.UID)
			}
		}
		if uid == 0 {
			return 0, fmt.Errorf("папка обновилась, откройте список писем заново")
		}
		if uid < before {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo, nil
}

func folderEntry(row *imapclient.FetchMessageBuffer) FolderEntry {
	result := FolderEntry{Fetched: Fetched{UID: uint32(row.UID)}}
	if env := row.Envelope; env != nil {
		result.MessageID, result.Subject, result.Date = env.MessageID, DecodeHeader(env.Subject), env.Date
		if len(env.From) > 0 {
			result.FromName = DecodeHeader(env.From[0].Name)
			if env.From[0].Mailbox != "" && env.From[0].Host != "" {
				result.FromAddr = env.From[0].Addr()
			}
		}
		if addr := addrList(env.ReplyTo); len(addr) > 0 {
			result.ReplyTo = addr[0]
		}
		result.InReplyTo, result.To, result.Cc = cleanIDs(env.InReplyTo), addrList(env.To), addrList(env.Cc)
	}
	for _, flag := range row.Flags {
		result.Seen = result.Seen || strings.EqualFold(string(flag), string(imap.FlagSeen))
		result.Starred = result.Starred || strings.EqualFold(string(flag), string(imap.FlagFlagged))
	}
	return result
}

func (s *Session) checkFolderPosition(folder string, validity uint32, readOnly bool) error {
	selected, err := s.c.Select(folder, &imap.SelectOptions{ReadOnly: readOnly}).Wait()
	if err != nil {
		return err
	}
	if validity == 0 || selected.UIDValidity != validity {
		return fmt.Errorf("папка обновилась, откройте список писем заново")
	}
	return nil
}

func (s *Session) selectedFolderEntry(uid uint32) (FolderEntry, bool, error) {
	header := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader,
		HeaderFields: []string{"References", "List-Unsubscribe"}, Peek: true}
	rows, err := s.c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, BodySection: []*imap.FetchItemBodySection{header},
	}).Collect()
	if err != nil || len(rows) == 0 {
		return FolderEntry{}, false, err
	}
	entry := folderEntry(rows[0])
	entry.Refs, entry.ListUnsub = parseHeader(string(rows[0].FindBodySection(header)))
	return entry, true, nil
}

func (s *Session) OpenFolderMessage(folder string, uid, validity uint32, body, files bool) (FolderMessage, error) {
	var result FolderMessage
	if err := s.checkFolderPosition(folder, validity, true); err != nil {
		return result, err
	}
	entry, found, err := s.selectedFolderEntry(uid)
	if err != nil {
		return result, err
	}
	if !found {
		return result, fmt.Errorf("письмо перемещено или удалено, обновите список")
	}
	result.FolderEntry = entry
	if body {
		bodies, err := s.fetchRichSelected([]uint32{uid})
		if err != nil {
			return result, err
		}
		result.Body = bodies[uid]
	}
	if files {
		result.Files, err = s.fetchAttachmentsSelected(uid, MaxOutgoingBytes, MaxOutgoingBytes)
	} else if body {
		var parts []attachmentPart
		parts, err = s.attachmentParts(uid)
		for _, part := range parts {
			result.FileNames = append(result.FileNames, part.filename)
		}
	}
	return result, err
}

func (s *Session) ChangeFolderFlag(folder string, uid, validity uint32, flag string) error {
	var value imap.Flag
	op := imap.StoreFlagsAdd
	switch flag {
	case "read":
		value = imap.FlagSeen
	case "unread":
		value, op = imap.FlagSeen, imap.StoreFlagsDel
	case "star":
		value = imap.FlagFlagged
	case "unstar":
		value, op = imap.FlagFlagged, imap.StoreFlagsDel
	default:
		return fmt.Errorf("неизвестная отметка")
	}
	if err := s.checkFolderPosition(folder, validity, false); err != nil {
		return err
	}
	if err := s.c.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{value}}, nil).Close(); err != nil {
		return err
	}
	entry, found, err := s.selectedFolderEntry(uid)
	if err != nil {
		return err
	}
	expected := op == imap.StoreFlagsAdd
	if !found || (value == imap.FlagSeen && expected != entry.Seen) ||
		(value == imap.FlagFlagged && expected != entry.Starred) {
		return fmt.Errorf("сервер не подтвердил отметку письма")
	}
	return nil
}

func (s *Session) MoveFolderEntry(folder string, uid, validity uint32, destination string) error {
	if folder == destination {
		return nil
	}
	if !s.c.Caps().Has(imap.CapMove) {
		return fmt.Errorf("этот сервер не поддерживает перенос отдельного письма через IMAP MOVE")
	}
	if err := s.checkFolderPosition(folder, validity, false); err != nil {
		return err
	}
	_, found, err := s.selectedFolderEntry(uid)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("письмо уже перемещено или удалено, обновите список")
	}
	if _, err := s.c.Move(imap.UIDSetNum(imap.UID(uid)), destination).Wait(); err != nil {
		return err
	}
	_, stillPresent, err := s.selectedFolderEntry(uid)
	if err != nil {
		return err
	}
	if stillPresent {
		return fmt.Errorf("сервер оставил письмо в папке %q", folder)
	}
	return nil
}

func SpecialFolder(boxes []Mailbox, attr imap.MailboxAttr, names ...string) string {
	for _, box := range boxes {
		if box.Selectable() && box.has(attr) {
			return box.Name
		}
	}
	for _, box := range boxes {
		for _, name := range names {
			if box.Selectable() && (strings.EqualFold(box.Name, name) ||
				strings.HasSuffix(strings.ToLower(box.Name), "/"+strings.ToLower(name))) {
				return box.Name
			}
		}
	}
	return ""
}

func (s *Session) FolderAttachment(folder string, uid, validity uint32, index int) (*Attachment, error) {
	if err := s.checkFolderPosition(folder, validity, true); err != nil {
		return nil, err
	}
	parts, err := s.attachmentParts(uid)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(parts) {
		return nil, fmt.Errorf("вложение не найдено")
	}
	part := parts[index]
	if part.size > MaxOutgoingBytes {
		return nil, fmt.Errorf("вложение превышает допустимый размер")
	}
	return s.fetchAttachmentPart(uid, part, MaxOutgoingBytes)
}
