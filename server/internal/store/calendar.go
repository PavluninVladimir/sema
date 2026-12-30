package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/google"
)

const calendarSchema = `
CREATE TABLE IF NOT EXISTS calendar_events (
	id TEXT PRIMARY KEY,
	calendar TEXT NOT NULL,
	remote_id TEXT NOT NULL,
	invite_uid TEXT NOT NULL DEFAULT '',
	revision INTEGER NOT NULL,
	date_only INTEGER NOT NULL,
	start_at TEXT NOT NULL,
	end_at TEXT NOT NULL,
	content BLOB NOT NULL,
	visible INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS account_address_books (
	account TEXT PRIMARY KEY,
	payload BLOB NOT NULL,
	synced_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS calendar_cursors (
	id TEXT PRIMARY KEY,
	cursor TEXT NOT NULL,
	full_sync TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_calendar_events_range ON calendar_events(date_only, start_at, end_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_calendar_events_remote ON calendar_events(calendar, remote_id) WHERE remote_id <> '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_calendar_events_invite ON calendar_events(calendar, invite_uid) WHERE invite_uid <> '';
`

var ErrCalendarRevision = errors.New("событие изменилось, откройте его заново")

func (s *Store) CalendarEvent(id string) (calendar.Event, error) {
	var event calendar.Event
	var content []byte
	err := s.db.QueryRow(`SELECT content, revision FROM calendar_events WHERE id=? AND visible=1`, id).
		Scan(&content, &event.Revision)
	if err != nil {
		return event, err
	}
	return event, json.Unmarshal(content, &event)
}

func (s *Store) CalendarInvitation(uid string) (calendar.Event, error) {
	var event calendar.Event
	var content []byte
	err := s.db.QueryRow(`SELECT content, revision FROM calendar_events
		WHERE invite_uid=? AND visible=1 ORDER BY revision DESC LIMIT 1`, uid).
		Scan(&content, &event.Revision)
	if err != nil {
		return event, err
	}
	return event, json.Unmarshal(content, &event)
}

func (s *Store) CalendarEvents(from, to time.Time) ([]calendar.Event, error) {
	rows, err := s.db.Query(`SELECT content, revision FROM calendar_events
		WHERE visible=1 AND ((date_only=1 AND start_at < ? AND end_at > ?)
			OR (date_only=0 AND start_at < ? AND end_at > ?))
		ORDER BY start_at, id`,
		to.Format(time.DateOnly), from.Format(time.DateOnly),
		to.UTC().Format(time.RFC3339), from.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []calendar.Event
	for rows.Next() {
		var event calendar.Event
		var content []byte
		if err := rows.Scan(&content, &event.Revision); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(content, &event); err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

func (s *Store) SaveCalendarEventWithTasks(event calendar.Event, change *MeetingChange, updates ...AgendaSourceUpdate) error {
	previous := event.Revision
	event.Revision++
	start, end, content, err := calendarFields(event)
	if err != nil {
		return err
	}
	return s.writeCalendarAndAgenda(change, updates, func(db agendaExec) error {
		if previous == 0 {
			return calendarChange(db.Exec(`INSERT INTO calendar_events
				(id, calendar, remote_id, invite_uid, revision, date_only, start_at, end_at, content)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
				event.ID, event.Calendar, event.RemoteID, event.InviteUID, event.Revision, event.AllDay, start, end, content))
		}
		return calendarChange(db.Exec(`UPDATE calendar_events SET calendar=?, remote_id=?, invite_uid=?,
			revision=?, date_only=?, start_at=?, end_at=?, content=? WHERE id=? AND revision=?`,
			event.Calendar, event.RemoteID, event.InviteUID, event.Revision, event.AllDay, start, end, content, event.ID, previous))
	})
}

func (s *Store) DeleteCalendarEventWithTasks(id string, revision int64, change *MeetingChange, updates ...AgendaSourceUpdate) error {
	err := s.writeCalendarAndAgenda(change, updates, func(db agendaExec) error {
		return calendarChange(db.Exec(`DELETE FROM calendar_events WHERE id=? AND revision=?`, id, revision))
	})
	if err == nil {
		s.signalChanged()
	}
	return err
}

func (s *Store) writeCalendarAndAgenda(change *MeetingChange, updates []AgendaSourceUpdate, write func(agendaExec) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := write(tx); err != nil {
		return err
	}
	if err := change.apply(tx); err != nil {
		return err
	}
	for _, update := range updates {
		if err := recordAgendaUpdate(tx, update); err != nil {
			return err
		}
	}
	signals, err := syncMeetingSignals(tx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if signals || change != nil && change.Cancel {
		s.signalChanged()
	}
	return nil
}

func calendarChange(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrCalendarRevision
	}
	return err
}

const calendarAccountPrefix = "calendar.account."

func CalendarSettingsPrefix(account string) string {
	sum := sha256.Sum256([]byte(account))
	return fmt.Sprintf("%s%x.", calendarAccountPrefix, sum[:16])
}

func (s *Store) CalendarCollections(account string) ([]calendar.Collection, error) {
	var list []calendar.Collection
	err := json.Unmarshal([]byte(s.Setting(CalendarSettingsPrefix(account)+"collections", "[]")), &list)
	return list, err
}

func (s *Store) SaveCalendarCollections(account string, list []calendar.Collection) error {
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.SetSetting(CalendarSettingsPrefix(account)+"collections", string(data))
}

func (s *Store) CalendarCursor(id string) (string, time.Time, error) {
	var cursor, full string
	err := s.db.QueryRow(`SELECT cursor, full_sync FROM calendar_cursors WHERE id=?`, id).Scan(&cursor, &full)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, err
	}
	at, err := time.Parse(time.RFC3339, full)
	return cursor, at, err
}

// ApplyCalendarChanges обновляет записи и курсор одним коммитом.
func (s *Store) ApplyCalendarChanges(id string, changes calendar.Changes, full bool, lastFull time.Time, agendaTargets ...string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if full {
		if _, err := tx.Exec(`UPDATE calendar_events SET visible=0 WHERE calendar=?`, id); err != nil {
			return err
		}
	}
	var meetingsChanged bool
	for _, event := range changes.Events {
		var stored []byte
		err := tx.QueryRow(`SELECT content FROM calendar_events WHERE calendar=? AND remote_id=?`,
			id, event.RemoteID).Scan(&stored)
		switch {
		case err == nil:
			var before calendar.Event
			if err := json.Unmarshal(stored, &before); err != nil {
				return err
			}
			event.ID = before.ID
			if days := MeetingDayDelta(before, event); days != 0 {
				changed, err := syncMeetingChange(tx, MeetingChange{Key: MeetingKey{Source: id, Event: before.ID}, Days: days})
				if err != nil {
					return err
				}
				meetingsChanged = meetingsChanged || changed
			}
			if before.ReservationKey != "" && event.ReservationKey == "" {
				event.ReservationKey = before.ReservationKey
			}
			event.Revision = before.Revision
			if event.RemoteVersion != before.RemoteVersion {
				event.Revision++
			}
			event.SourceMessage, event.InviteUID, event.InviteSequence = before.SourceMessage, before.InviteUID, before.InviteSequence
		case errors.Is(err, sql.ErrNoRows):
			event.ID = rand.Text()
			event.Revision = 1
		default:
			return err
		}
		start, end, content, err := calendarFields(event)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO calendar_events
			(id, calendar, remote_id, invite_uid, revision, date_only, start_at, end_at, content, visible)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
			ON CONFLICT(id) DO UPDATE SET revision=excluded.revision, date_only=excluded.date_only,
			start_at=excluded.start_at, end_at=excluded.end_at, content=excluded.content, visible=1`,
			event.ID, id, event.RemoteID, event.InviteUID, event.Revision, event.AllDay, start, end, content); err != nil {
			return err
		}
		if len(agendaTargets) > 0 {
			if err := recordAgendaUpdate(tx, AgendaSourceUpdate{Event: event, Targets: agendaTargets}); err != nil {
				return err
			}
		}
	}
	for _, remote := range changes.Cancelled {
		if len(agendaTargets) > 0 {
			event := calendar.Event{Calendar: id, RemoteID: remote}
			if err := recordAgendaUpdate(tx, AgendaSourceUpdate{Event: event, Targets: agendaTargets, Remove: true}); err != nil {
				return err
			}
		}
		// Только явная отмена. Невидимость за границей окна полной
		// синхронизации не удаляет ни встречу, ни связанные задачи.
		var eventID string
		err := tx.QueryRow("DELETE FROM calendar_events WHERE calendar=? AND remote_id=? AND remote_id<>'' RETURNING id", id, remote).Scan(&eventID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := syncMeetingChange(tx, MeetingChange{Key: MeetingKey{Source: id, Event: eventID}, Cancel: true}); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO calendar_cursors(id, cursor, full_sync) VALUES(?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET cursor=excluded.cursor, full_sync=excluded.full_sync`,
		id, changes.Cursor, lastFull.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	signals, err := syncMeetingSignals(tx)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil && (signals || meetingsChanged || len(changes.Cancelled) > 0) {
		s.signalChanged()
	}
	return err
}

func calendarFields(e calendar.Event) (start, end string, body []byte, err error) {
	start, end = e.StartDate, e.EndDate
	if !e.AllDay {
		start, end = e.Start.UTC().Format(time.RFC3339), e.End.UTC().Format(time.RFC3339)
	}
	body, err = json.Marshal(e)
	return
}

func (s *Store) SaveAddressBook(account string, contacts []google.AddressContact) error {
	data, err := json.Marshal(contacts)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO account_address_books(account, payload, synced_at)
		VALUES(?, ?, ?) ON CONFLICT(account) DO UPDATE SET payload=excluded.payload, synced_at=excluded.synced_at`,
		account, data, time.Now().UTC().Format(time.RFC3339))
	return err
}

func (s *Store) AddressBook(account string) ([]google.AddressContact, string, error) {
	var raw []byte
	var stamp string
	err := s.db.QueryRow(`SELECT payload, synced_at FROM account_address_books WHERE account=?`, account).Scan(&raw, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	var contacts []google.AddressContact
	err = json.Unmarshal(raw, &contacts)
	return contacts, stamp, err
}
