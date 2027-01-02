package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"strings"
	"time"
)

type savedMeeting struct {
	Stamp  string
	Body   ews.DeskBody
	Guests []ews.MeetingGuest
	Issue  string
	Files  []ews.DeskFile
}

func meetingObject(scope deskSourceKey, e calendar.Event, part string) string {
	return offlineKey(scope, "meeting", e.Calendar, e.ID, part)
}

func (s *Server) meetingContent(e calendar.Event) (ews.DeskBody, []ews.DeskFile, error) {
	conf := s.eng.DeskMailConfig(strings.TrimPrefix(e.Calendar, "ews:"))
	if conf == nil {
		return s.eng.DeskMeetingBody(e)
	}
	scope := deskMailboxKey(strings.TrimPrefix(e.Calendar, "ews:"), conf)
	st := s.eng.Store()
	key := meetingObject(scope, e, "body")
	var saved savedMeeting
	if !st.DeskObject(scope.name, key, &saved).IsZero() && saved.Stamp == meetingStamp(e) {
		saved.Body.Guests, saved.Body.ProposalIssue = saved.Guests, saved.Issue
		return saved.Body, saved.Files, nil
	}
	body, files, err := s.eng.DeskMeetingBody(e)
	if err == nil && st.SecretsEncrypted() && s.currentMailbox(scope) {
		_ = st.SaveDeskObject(scope.name, key, 24*time.Hour, savedMeeting{meetingStamp(e), body, body.Guests, body.ProposalIssue, files})
	}
	return body, files, err
}

func (s *Server) currentMailbox(k deskSourceKey) bool {
	cfg := s.eng.DeskMailConfig(k.name)
	return cfg != nil && deskMailboxKey(k.name, cfg) == k
}

func (s *Server) warmMeetingContent(scope deskSourceKey, events []calendar.Event) {
	d := &s.deskData
	ctx := d.syncer.parent
	if len(events) == 0 || ctx == nil || ctx.Err() != nil || !s.eng.Store().SecretsEncrypted() {
		return
	}
	job := offlineKey(scope, "calendar-sync", events[0].ID)
	if _, busy := d.offline.LoadOrStore(job, true); busy {
		return
	}
	go func() {
		defer d.offline.Delete(job)
		for _, e := range events {
			if ctx.Err() != nil || !s.currentMailbox(scope) {
				return
			}
			if e.RemoteID == "" || e.InviteStatus == "Cancelled" || e.Calendar != "ews:"+scope.name {
				continue
			}
			_, files, err := s.meetingContent(e)
			if err != nil {
				if temporaryMailError(err) {
					return
				}
				continue
			}
			for _, f := range files {
				if ctx.Err() != nil || !s.currentMailbox(scope) {
					return
				}
				if f.ID.ID == "" || f.Size < 0 || f.Size > mail.MaxOutgoingBytes {
					continue
				}
				id := meetingObject(scope, e, f.ID.ID)
				if s.eng.Store().HasDeskObject(scope.name, id) {
					continue
				}
				data, err := s.eng.DeskMeetingFiles(scope.name, []string{f.ID.ID}, mail.MaxOutgoingBytes)
				if b, found := data[f.ID.ID]; err == nil && found && s.currentMailbox(scope) {
					_ = s.eng.Store().SaveDeskObject(scope.name, id, 24*time.Hour, b)
				}
			}
		}
	}()
}
