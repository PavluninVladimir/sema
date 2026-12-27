package store

import (
	"encoding/json"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// A snapshot is not a local calendar and cannot be edited or synced back.
// Keep connection identity inside the authenticated ciphertext.
type meetingSnapshot struct {
	Account, Connection string
	From, To, Loaded    time.Time
	Events              []calendar.Event
}

func (s *Store) SaveMeetingSnapshot(account, connection string, from, to, loaded time.Time, events []calendar.Event) error {
	if s.box == nil {
		return nil
	}
	raw, err := json.Marshal(meetingSnapshot{account, connection, from, to, loaded, events})
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal(string(raw))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO desk_meetings(account,start,expires,payload) VALUES(?,?,?,?)
 ON CONFLICT(account,start) DO UPDATE SET expires=excluded.expires,payload=excluded.payload`,
		account, from.Unix(), loaded.Add(24*time.Hour).Unix(), sealed)
	return err
}

func (s *Store) MeetingSnapshot(account, connection string, from, to time.Time) ([]calendar.Event, time.Time) {
	if s.box == nil {
		return nil, time.Time{}
	}
	var sealed string
	if s.db.QueryRow("SELECT payload FROM desk_meetings WHERE account=? AND start=? AND expires>unixepoch()", account, from.Unix()).Scan(&sealed) != nil {
		return nil, time.Time{}
	}
	raw, err := s.box.Open(sealed)
	var m meetingSnapshot
	if err != nil || json.Unmarshal([]byte(raw), &m) != nil || m.Account != account || m.Connection != connection || !m.From.Equal(from) || !m.To.Equal(to) || time.Since(m.Loaded) >= 24*time.Hour || m.Loaded.After(time.Now()) {
		return nil, time.Time{}
	}
	return m.Events, m.Loaded
}
