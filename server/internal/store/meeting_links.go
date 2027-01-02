package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// Стабильная пара источника и вхождения. UID серии и цвет не уникальны.
type MeetingKey struct{ Source, Event string }
type MeetingBinding struct {
	Project, Title string
	Version        int64
	Cancelled      bool
	Tasks          []PersonalTask
}

func (s *Store) migrateMeetingLinks() error {
	if s.hasColumn("personal_tasks", "cancelled") {
		return nil
	}
	return s.workTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
 ALTER TABLE personal_tasks ADD COLUMN cancelled INTEGER NOT NULL DEFAULT 0;
 CREATE TABLE meeting_bindings(source TEXT,event TEXT,project TEXT NOT NULL,title TEXT NOT NULL,version INTEGER NOT NULL,cancelled INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(source,event));
 CREATE TABLE meeting_tasks(source TEXT,event TEXT,task TEXT,PRIMARY KEY(source,event,task));
 CREATE INDEX meeting_by_task ON meeting_tasks(task);
 CREATE TRIGGER meeting_remove_task AFTER DELETE ON personal_tasks BEGIN DELETE FROM meeting_tasks WHERE task=old.id; END;
 DROP TRIGGER work_check_UPDATE;
 ` + taskCheckTrigger("UPDATE", " AND NOT new.cancelled"))
		return err
	})
}

// MeetingBindings не загружает описания или содержимое документов.
func (s *Store) MeetingBindings() (map[MeetingKey]MeetingBinding, error) {
	return meetingBindings(s.db, nil)
}

func meetingBindings(db meetingQuery, only *MeetingKey) (map[MeetingKey]MeetingBinding, error) {
	query := `SELECT b.source,b.event,b.project,b.title,b.version,b.cancelled,
 COALESCE(t.id,''),COALESCE(t.title,''),COALESCE(t.due,''),COALESCE(t.done,0),COALESCE(t.version,0),COALESCE(t.reminder,''),COALESCE(t.zone,'')
 FROM meeting_bindings b LEFT JOIN meeting_tasks l USING(source,event) LEFT JOIN personal_tasks t ON t.id=l.task`
	var args []any
	if only != nil {
		query += " WHERE b.source=? AND b.event=?"
		args = []any{only.Source, only.Event}
	}
	rows, err := db.Query(query+" ORDER BY b.source,b.event,t.due,t.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[MeetingKey]MeetingBinding{}
	for rows.Next() {
		var k MeetingKey
		var b MeetingBinding
		var t PersonalTask
		if err := rows.Scan(&k.Source, &k.Event, &b.Project, &b.Title, &b.Version, &b.Cancelled, &t.ID, &t.Title, &t.Due, &t.Done, &t.Version, &t.Reminder, &t.Zone); err != nil {
			return nil, err
		}
		if t.ID != "" {
			b.Tasks = append(result[k].Tasks, t)
		}
		result[k] = b
	}
	return result, rows.Err()
}

func (s *Store) BindMeeting(k MeetingKey, project, title string, version int64, tasks []string) error {
	if k.Source == "" || k.Event == "" {
		return ErrCalendarRevision
	}
	var signals bool
	err := s.workTx(func(tx *sql.Tx) error {
		if project != "" {
			var ok bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?)", project).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return errors.New("Проект уже недоступен.")
			}
		}
		if version == 0 {
			if err := calendarChange(tx.Exec("INSERT INTO meeting_bindings(source,event,project,title,version) VALUES(?,?,?,?,1) ON CONFLICT DO NOTHING", k.Source, k.Event, project, title)); err != nil {
				return err
			}
		} else if err := calendarChange(tx.Exec("UPDATE meeting_bindings SET project=?,title=?,version=version+1 WHERE source=? AND event=? AND version=? AND cancelled=0", project, title, k.Source, k.Event, version)); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM meeting_tasks WHERE source=? AND event=?", k.Source, k.Event); err != nil {
			return err
		}
		for _, id := range tasks {
			if err := calendarChange(tx.Exec("INSERT INTO meeting_tasks(source,event,task) SELECT ?,?,id FROM personal_tasks WHERE id=?", k.Source, k.Event, id)); err != nil {
				return err
			}
		}
		var err error
		signals, err = syncMeetingSignals(tx)
		return err
	})
	if err == nil && signals {
		s.signalChanged()
	}
	return err
}

type MeetingChange struct {
	Key         MeetingKey
	Binding     MeetingBinding
	Days        int
	Cancel      bool
	Skip        map[string]bool
	ExchangeIDs map[string]string
}

func (c *MeetingChange) apply(tx *sql.Tx) error {
	if err := c.applyTasks(tx); err != nil {
		return err
	}
	if c == nil || len(c.ExchangeIDs) == 0 {
		return nil
	}
	// Для Exchange дата входит в ключ вхождения. Связи переносятся
	// в том же коммите, в том числе при смене времени внутри дня.
	for before, after := range c.ExchangeIDs {
		res, err := tx.Exec("UPDATE meeting_bindings SET event=?,version=version+1 WHERE source=? AND event=? AND cancelled=0", after, c.Key.Source, before)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if _, err := tx.Exec("UPDATE meeting_tasks SET event=? WHERE source=? AND event=?", after, c.Key.Source, before); err != nil {
			return err
		}
	}
	return nil
}

func (c *MeetingChange) applyTasks(tx *sql.Tx) error {
	if c == nil || c.Binding.Version == 0 || (!c.Cancel && c.Days == 0) {
		return nil
	}
	if err := calendarChange(tx.Exec("UPDATE meeting_bindings SET cancelled=?,version=version+1 WHERE source=? AND event=? AND version=? AND cancelled=0", c.Cancel, c.Key.Source, c.Key.Event, c.Binding.Version)); err != nil {
		return err
	}
	for _, task := range c.Binding.Tasks {
		if task.Done {
			continue
		}
		var err error
		if c.Cancel {
			task.Done = true
			err = calendarChange(tx.Exec("UPDATE personal_tasks SET done=1,cancelled=1,started=0,version=version+1 WHERE id=? AND version=?", task.ID, task.Version))
		} else {
			if task.Due == "" || c.Skip[task.ID] {
				continue
			}
			due, e := time.Parse(time.DateOnly, task.Due)
			if e != nil {
				return e
			}
			task.Due = due.AddDate(0, 0, c.Days).Format(time.DateOnly)
			if !validDay(task.Due) {
				return errors.New("Дата срока выходит за допустимые границы.")
			}
			err = calendarChange(tx.Exec("UPDATE personal_tasks SET due=?,version=version+1 WHERE id=? AND version=?", task.Due, task.ID, task.Version))
		}
		if err != nil {
			return err
		}
		if err := taskReminder(tx, task); err != nil {
			return err
		}
	}
	return nil
}

// MeetingDayDelta сохраняет смещение гражданских дат даже в сутки
// перехода на летнее время. Для события на весь день часовой пояс не нужен.
func MeetingDayDelta(old, next calendar.Event) int {
	date := func(e calendar.Event) time.Time {
		day := e.StartDate
		if !e.AllDay {
			day = e.Start.In(time.Local).Format(time.DateOnly)
		}
		t, _ := time.Parse(time.DateOnly, day)
		return t
	}
	from, to := date(old), date(next)
	if from.IsZero() || to.IsZero() {
		return 0
	}
	return int(to.Sub(from) / (24 * time.Hour))
}

// Синхронизация уже получила подтверждённое изменение от календаря.
// Считываем связь в транзакции курсора и только для этого вхождения.
func syncMeetingChange(tx *sql.Tx, change MeetingChange) (bool, error) {
	k := change.Key
	bindings, err := meetingBindings(tx, &k)
	if err != nil {
		return false, err
	}
	b, ok := bindings[k]
	if !ok || b.Cancelled {
		return false, nil
	}
	change.Binding = b
	return true, change.apply(tx)
}

func (s *Store) RecordExchangeChange(c *MeetingChange, updates ...AgendaSourceUpdate) error {
	return s.writeCalendarAndAgenda(c, updates, func(agendaExec) error { return nil })
}

func (s *Store) SaveCalendarEvent(event calendar.Event, updates ...AgendaSourceUpdate) error {
	return s.SaveCalendarEventWithTasks(event, nil, updates...)
}
func (s *Store) DeleteCalendarEvent(id string, revision int64, updates ...AgendaSourceUpdate) error {
	return s.DeleteCalendarEventWithTasks(id, revision, nil, updates...)
}

// TaskMeetings сохраняет название исходной встречи после отмены. Отсутствие
// сообщения в кэше Exchange само по себе отменой не является.
type TaskMeeting struct {
	Event, Title string
	Cancelled    bool
}

func (s *Store) TaskMeetings(task string) ([]TaskMeeting, error) {
	rows, err := s.db.Query(`SELECT b.event,b.title,b.cancelled FROM meeting_tasks l JOIN meeting_bindings b USING(source,event) WHERE l.task=? ORDER BY b.cancelled,b.title,b.event`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []TaskMeeting
	for rows.Next() {
		var item TaskMeeting
		if err := rows.Scan(&item.Event, &item.Title, &item.Cancelled); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
