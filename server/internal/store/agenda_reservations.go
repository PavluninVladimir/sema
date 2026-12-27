package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/google/uuid"
)

const agendaReservationsSchema = `
CREATE TABLE IF NOT EXISTS agenda_reservations (
	source TEXT NOT NULL,
	source_ref TEXT NOT NULL,
	source_id TEXT NOT NULL,
	invite_uid TEXT NOT NULL,
	occurrence TEXT NOT NULL,
	target TEXT NOT NULL,
	key TEXT NOT NULL UNIQUE,
	start_at TEXT NOT NULL,
	end_at TEXT NOT NULL,
	remove INTEGER NOT NULL,
	generation INTEGER NOT NULL DEFAULT 1,
	applied INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY(source, source_ref, target)
);
CREATE TABLE IF NOT EXISTS agenda_placements (
	target TEXT NOT NULL,
	key TEXT NOT NULL,
	remote_id TEXT NOT NULL DEFAULT '',
	version TEXT NOT NULL DEFAULT '',
	PRIMARY KEY(target,key)
);
CREATE TABLE IF NOT EXISTS agenda_placement_attempts (
	target TEXT NOT NULL,
	key TEXT NOT NULL,
	remote_id TEXT NOT NULL,
	version TEXT NOT NULL,
	start_at TEXT NOT NULL,
	end_at TEXT NOT NULL,
	remove INTEGER NOT NULL,
	PRIMARY KEY(target,key)
);
`

type AgendaWork struct {
	Source, SourceID, Target, Key string
	InviteUID, Occurrence         string
	Start, End                    time.Time
	Remove                        bool
	Generation                    int64
}

type AgendaSourceUpdate struct {
	Event   calendar.Event
	Targets []string
	Remove  bool
}

type AgendaPlacement struct {
	calendar.ReservationState
	Exists bool
}

type agendaExec interface {
	Exec(string, ...any) (sql.Result, error)
}

func recordAgendaUpdate(db agendaExec, update AgendaSourceUpdate) error {
	event := update.Event
	ref := event.ReservationIdentity()
	if ref == "" || event.ReservationKey != "" {
		return nil
	}
	start, end, confirmed := event.ReservationTimes()
	remove := update.Remove || event.AgendaFree || event.InviteStatus == "Cancelled"
	if !remove && !confirmed {
		return nil
	}
	uid, occurrence := event.ReservationInvitation()
	if !remove && (event.RecurringID != "" || len(event.Recurrence) > 0) && occurrence == "" {
		return nil
	}
	ended := confirmed && !end.After(time.Now())
	for _, target := range update.Targets {
		if target == "" || event.Calendar == target {
			continue
		}
		if remove {
			if _, err := db.Exec(`UPDATE agenda_reservations SET remove=1, generation=generation+1
				WHERE source=? AND source_ref=? AND target=? AND remove=0`, event.Calendar, ref, target); err != nil {
				return err
			}
			continue
		}
		if ended {
			// Пропускаем события, завершившиеся до включения правила. Если
			// действующий оригинал перенесли в прошлое, снимаем его резерв.
			if _, err := db.Exec(`UPDATE agenda_reservations SET remove=1, generation=generation+1
				WHERE source=? AND source_ref=? AND target=? AND remove=0 AND (start_at<>? OR end_at<>?)`,
				event.Calendar, ref, target, start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)); err != nil {
				return err
			}
			continue
		}
		if _, err := db.Exec(`INSERT INTO agenda_reservations(source, source_ref, source_id, invite_uid, occurrence, target, key, start_at, end_at, remove)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
			ON CONFLICT(source, source_ref, target) DO UPDATE SET source_id=excluded.source_id,
			key=CASE WHEN remove=1 AND applied=generation THEN excluded.key ELSE key END,
			start_at=excluded.start_at, end_at=excluded.end_at, invite_uid=excluded.invite_uid, occurrence=excluded.occurrence, remove=0,
			generation=agenda_reservations.generation+1
			WHERE start_at<>excluded.start_at OR end_at<>excluded.end_at OR remove<>0 OR source_id<>excluded.source_id OR invite_uid<>excluded.invite_uid OR occurrence<>excluded.occurrence`,
			event.Calendar, ref, event.ID, uid, occurrence, target, uuid.NewString(),
			start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) RecordAgendaUpdates(updates ...AgendaSourceUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, update := range updates {
		if err := recordAgendaUpdate(tx, update); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) PendingAgendaWork() ([]AgendaWork, error) {
	rows, err := s.db.Query(`SELECT source, source_id, target, key, invite_uid, occurrence, start_at, end_at, remove, generation
		FROM agenda_reservations WHERE generation<>applied`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgendaWork
	for rows.Next() {
		var w AgendaWork
		var start, end string
		if err := rows.Scan(&w.Source, &w.SourceID, &w.Target, &w.Key, &w.InviteUID, &w.Occurrence, &start, &end, &w.Remove, &w.Generation); err != nil {
			return nil, err
		}
		w.Start, err = time.Parse(time.RFC3339Nano, start)
		if err != nil {
			return nil, err
		}
		w.End, err = time.Parse(time.RFC3339Nano, end)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) AgendaPendingCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM agenda_reservations WHERE generation<>applied`).Scan(&n)
	return n, err
}

func (s *Store) AgendaWorkCurrent(w AgendaWork) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM agenda_reservations WHERE key=? AND generation=? AND generation<>applied)`,
		w.Key, w.Generation).Scan(&exists)
	return exists, err
}

func (s *Store) FinishAgendaWork(w AgendaWork) error {
	_, err := s.db.Exec(`UPDATE agenda_reservations SET applied=? WHERE key=? AND generation=?`, w.Generation, w.Key, w.Generation)
	return err
}

func (s *Store) AgendaOriginal(key, target string) string {
	var id string
	_ = s.db.QueryRow(`SELECT source_id FROM agenda_reservations WHERE key=? AND target=? AND remove=0`, key, target).Scan(&id)
	return id
}

func (s *Store) AgendaPlacement(target, key string) (p AgendaPlacement, err error) {
	var start, end string
	err = s.db.QueryRow(`WITH wanted(target,key) AS (VALUES (?,?))
		SELECT COALESCE(p.remote_id,''), COALESCE(p.version,''), p.key IS NOT NULL OR a.key IS NOT NULL,
		COALESCE(a.remote_id,''), COALESCE(a.version,''), COALESCE(a.start_at,''), COALESCE(a.end_at,''), COALESCE(a.remove,0)
		FROM wanted LEFT JOIN agenda_placements p USING(target,key)
		LEFT JOIN agenda_placement_attempts a USING(target,key)`, target, key).
		Scan(&p.RemoteID, &p.Version, &p.Exists, &p.Attempt.RemoteID, &p.Attempt.Version, &start, &end, &p.Attempt.Remove)
	if err != nil || start == "" {
		return p, err
	}
	p.Attempt.Start, err = time.Parse(time.RFC3339Nano, start)
	if err != nil {
		return p, err
	}
	p.Attempt.End, err = time.Parse(time.RFC3339Nano, end)
	return p, err
}

// Провайдер без задаваемого клиентом ID получает ровно один запрос создания.
// В остальных случаях сохраняем намерение перед записью календаря.
func (s *Store) RecordAgendaAttempt(target, key string, attempt calendar.ReservationAttempt, singleCreate bool) error {
	res, err := s.db.Exec(`INSERT INTO agenda_placement_attempts(target,key,remote_id,version,start_at,end_at,remove)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(target,key) DO UPDATE SET remote_id=excluded.remote_id,
		version=excluded.version,start_at=excluded.start_at,end_at=excluded.end_at,remove=excluded.remove
		WHERE NOT ?`, target, key, attempt.RemoteID, attempt.Version, attempt.Start.UTC().Format(time.RFC3339Nano),
		attempt.End.UTC().Format(time.RFC3339Nano), attempt.Remove, singleCreate)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return calendar.ErrReservationPending
	}
	return err
}

func (s *Store) RememberAgendaPlacement(target, key, remoteID, version string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO agenda_placements(target,key,remote_id,version) VALUES(?,?,?,?)
		ON CONFLICT(target,key) DO UPDATE SET remote_id=excluded.remote_id, version=excluded.version`, target, key, remoteID, version); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM agenda_placement_attempts WHERE target=? AND key=?`, target, key); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RekeyAgendaWork(w AgendaWork) error {
	_, err := s.db.Exec(`UPDATE agenda_reservations SET key=?, generation=generation+1
		WHERE key=? AND generation=? AND generation<>applied AND remove=0`, uuid.NewString(), w.Key, w.Generation)
	return err
}

// CacheAgendaEvent меняет только строку с тем же служебным идентификатором.
func (s *Store) CacheAgendaEvent(event calendar.Event, remove bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cacheAgendaEvent(tx, event, remove); err != nil {
		return err
	}
	return tx.Commit()
}

func cacheAgendaEvent(tx *sql.Tx, event calendar.Event, remove bool) error {
	var old calendar.Event
	var content []byte
	var visible bool
	err := tx.QueryRow(`SELECT content, visible FROM calendar_events
		WHERE id=? OR (calendar=? AND remote_id<>'' AND remote_id=?)`,
		event.ID, event.Calendar, event.RemoteID).Scan(&content, &visible)
	switch {
	case err == nil:
		if err := json.Unmarshal(content, &old); err != nil {
			return err
		}
		if old.Calendar != event.Calendar || old.ReservationKey != event.ReservationKey {
			return calendar.ErrReservationChanged
		}
		event.ID = old.ID
		event.Revision = old.Revision
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if remove {
		if old.ID == "" {
			return nil
		}
		if _, err := tx.Exec(`DELETE FROM calendar_events WHERE id=? AND revision=?`, old.ID, old.Revision); err != nil {
			return err
		}
	} else {
		if visible && old.ID != "" && old.Start.Equal(event.Start) && old.End.Equal(event.End) &&
			old.RemoteVersion == event.RemoteVersion && old.Title == event.Title {
			return nil
		}
		event.Revision++
		start, end, content, err := calendarFields(event)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO calendar_events
			(id,calendar,remote_id,invite_uid,revision,date_only,start_at,end_at,content,visible)
			VALUES(?,?,?,'',?,0,?,?,?,1)
			ON CONFLICT(id) DO UPDATE SET revision=excluded.revision, start_at=excluded.start_at,
			end_at=excluded.end_at, content=excluded.content, visible=1`,
			event.ID, event.Calendar, event.RemoteID, event.Revision, start, end, content); err != nil {
			return err
		}
	}
	return nil
}
