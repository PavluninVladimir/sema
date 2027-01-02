package mail

import (
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// DeskOpenByMessageID resolves an archived envelope in one mailbox. A
// folder UID alone is unsafe after a move or a change of UIDVALIDITY.
func (s *Session) DeskOpenByMessageID(folder, messageID string, hint uint32, check func() error) (FolderMessage, bool, error) {
	id := strings.Trim(messageID, " <>")
	if id == "" || strings.ContainsAny(id, "<> \t\r\n") {
		return FolderMessage{}, false, fmt.Errorf("неверный идентификатор письма")
	}
	selected, err := s.c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return FolderMessage{}, false, err
	}
	if selected.NumMessages == 0 {
		return FolderMessage{}, false, nil
	}
	open := func(uids []imap.UID) (FolderMessage, bool, error) {
		if err := check(); err != nil {
			return FolderMessage{}, false, err
		}
		rows, err := s.c.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, Envelope: true}).Collect()
		if err != nil {
			return FolderMessage{}, false, err
		}
		for _, row := range rows {
			if row.Envelope == nil || strings.Trim(row.Envelope.MessageID, " <>") != id {
				continue
			}
			if err := check(); err != nil {
				return FolderMessage{}, false, err
			}
			entry, err := s.DeskOpen(folder, uint32(row.UID), selected.UIDValidity)
			if err != nil {
				return FolderMessage{}, false, err
			}
			if strings.Trim(entry.MessageID, " <>") == id {
				return entry, true, nil
			}
		}
		return FolderMessage{}, false, nil
	}
	if hint != 0 {
		if entry, found, err := open([]imap.UID{imap.UID(hint)}); found || err != nil {
			return entry, found, err
		}
	}
	if err := check(); err != nil {
		return FolderMessage{}, false, err
	}
	result, err := s.c.UIDSearch(&imap.SearchCriteria{
		Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: id}},
	}, nil).Wait()
	if err != nil {
		return FolderMessage{}, false, err
	}
	uids := result.AllUIDs()
	// IMAP header search is a substring search. Check exact envelope IDs
	// before fetching the body, even if the server returned one candidate.
	if len(uids) == 0 || len(uids) > 16 {
		return FolderMessage{}, false, nil
	}
	return open(uids)
}
