package api

import (
	"path/filepath"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func (s *Server) calendarFromInvitation(event calendar.Event) (calendar.Event, error) {
	files, err := s.eng.Store().AttachmentsOfMessage(event.SourceMessage)
	if err != nil {
		return event, err
	}
	for _, f := range files {
		if !strings.EqualFold(filepath.Ext(f.Filename), ".ics") && !strings.HasPrefix(f.MIME, "text/calendar") {
			continue
		}
		if f.Size > 512<<10 {
			continue
		}
		body, err := s.eng.FileBytes(f)
		if err != nil || len(body) > 512<<10 {
			continue
		}
		prefill, err := calendar.Invitation(body, event)
		if err != nil {
			continue
		}
		if prefill.InviteUID != "" {
			existing, err := s.eng.Store().CalendarInvitation(prefill.InviteUID)
			if err == nil {
				if prefill.InviteSequence <= existing.InviteSequence {
					return existing, nil
				}
				prefill.ID, prefill.Calendar, prefill.Revision = existing.ID, existing.Calendar, existing.Revision
				prefill.RemoteID, prefill.RemoteVersion = existing.RemoteID, existing.RemoteVersion
				prefill.RecurringID = existing.RecurringID
			}
		}
		return prefill, nil
	}
	return event, nil
}
